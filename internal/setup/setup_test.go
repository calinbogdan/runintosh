package setup

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/calinbogdan/runintosh/internal/config"
	"github.com/calinbogdan/runintosh/internal/github"
	"github.com/calinbogdan/runintosh/internal/prompt"
	"github.com/calinbogdan/runintosh/internal/runner"
)

// fakeAsk answers by title prefix; anything unscripted keeps its default.
type fakeAsk struct {
	answers map[string]any
	asked   []string
	offered []prompt.Option
}

func answer[T any](f *fakeAsk, title string, current T) (T, error) {
	f.asked = append(f.asked, title)
	for prefix, a := range f.answers {
		if strings.HasPrefix(title, prefix) {
			if err, ok := a.(error); ok {
				return current, err
			}
			return a.(T), nil
		}
	}
	return current, nil
}

func (f *fakeAsk) Multi(title string, o []prompt.Option, cur []string) ([]string, error) {
	f.offered = o
	return answer(f, title, cur)
}
func (f *fakeAsk) Choose(title, _ string, o []prompt.Option, cur string) (string, error) {
	f.offered = o
	return answer(f, title, cur)
}
func (f *fakeAsk) Text(title, _, cur string, _ func(string) error) (string, error) {
	return answer(f, title, cur)
}
func (f *fakeAsk) Secret(title, _, cur string, _ func(string) error) (string, error) {
	return answer(f, title, cur)
}
func (f *fakeAsk) Confirm(title, _ string, cur bool) (bool, error) { return answer(f, title, cur) }

type fakeMac struct {
	awake     bool
	records   bool
	autoLogin string
	noTools   bool
	reporting string // the config the reporter was started with
	reports   int    // how often it was started
	reportErr error
}

func (*fakeMac) Hostname() string               { return "Ana's Mac" }
func (m *fakeMac) HasDeveloperTools() bool      { return !m.noTools }
func (m *fakeMac) InstallDeveloperTools() error { m.noTools = false; return nil }
func (m *fakeMac) AutoLoginUser() string        { return m.autoLogin }
func (*fakeMac) OpenLoginSettings()             {}
func (m *fakeMac) KeepAwake(on bool) error      { m.awake = on; return nil }
func (m *fakeMac) KeepsAwake() bool             { return m.awake }
func (m *fakeMac) RecordJobs(on bool) error     { m.records = on; return nil }
func (m *fakeMac) Reporting() bool              { return m.reporting != "" }
func (m *fakeMac) Report(cfg string) error {
	if m.reportErr != nil {
		return m.reportErr
	}
	m.reporting = cfg
	if cfg != "" {
		m.reports++
	}
	return nil
}

// fakeGitHub is one repository, me/app, with a runner list and workflows.
type fakeGitHub struct {
	t        *testing.T
	user     string
	public   bool
	runners  []github.Runner
	files    map[string]string
	download string
	sum      string
	branches map[string]bool
	calls    []string
	scopes   []string
	tree     map[string]string
	pr       map[string]any
	logins   int
	closed   int
}

func (g *fakeGitHub) User() (string, error) { return g.user, nil }
func (g *fakeGitHub) KeptLogin() bool       { return g.logins == 0 }
func (g *fakeGitHub) Close()                { g.closed++ }
func (g *fakeGitHub) LogIn(scopes ...string) error {
	if g.user == "" {
		g.user = "me"
		g.logins++
	}
	g.scopes = append(g.scopes, scopes...)
	return nil
}

func (g *fakeGitHub) API(method, path string, body, into any) error {
	call := method + " " + path
	g.calls = append(g.calls, call)
	reply := func(v any) error {
		if into == nil {
			return nil
		}
		data, err := json.Marshal(v)
		if err != nil {
			g.t.Fatal(err)
		}
		return json.Unmarshal(data, into)
	}
	sent, _ := body.(map[string]any)
	const repo = "repos/me/app"
	route, _, _ := strings.Cut(call, "?")
	switch {
	case route == "GET user/repos":
		return json.Unmarshal([]byte(`[
			{"full_name":"me/public","permissions":{"admin":true}},
			{"full_name":"me/readonly","private":true},
			{"full_name":"me/old","private":true,"archived":true,"permissions":{"admin":true}},
			{"full_name":"me/app","private":true,"permissions":{"admin":true}}]`), into)
	case route == "GET "+repo:
		return reply(map[string]any{"full_name": "me/app", "private": !g.public, "default_branch": "main", "permissions": map[string]bool{"admin": true}})
	case route == "GET "+repo+"/actions/runners/downloads":
		return reply([]map[string]string{{"os": "linux", "architecture": "arm64"}, {"os": "osx", "architecture": "x64"}, {"os": "osx", "architecture": "arm64", "download_url": g.download, "sha256_checksum": g.sum}})
	case route == "GET "+repo+"/actions/runners":
		return reply(map[string]any{"runners": g.runners})
	case route == "POST "+repo+"/actions/runners/registration-token":
		// The fake config.sh gives runners IDs from 42 up, by folder.
		id, name := int64(42), "Ana-s-Mac"
		for slices.ContainsFunc(g.runners, func(r github.Runner) bool { return r.ID == id }) {
			id++
			name = fmt.Sprintf("Ana-s-Mac-%d", id-41)
		}
		g.runners = append(g.runners, macRunner(id, name))
		return reply(map[string]string{"token": "secret-token"})
	case strings.HasPrefix(route, "DELETE "+repo+"/actions/runners/"):
		g.runners = slices.DeleteFunc(g.runners, func(r github.Runner) bool { return strings.HasSuffix(route, fmt.Sprintf("/%d", r.ID)) })
		return nil
	case route == "GET "+repo+"/actions/workflows/ci.yml/runs":
		return reply(map[string]any{"workflow_runs": []map[string]int{{"id": 1}, {"id": 2}, {"id": 3}}})
	case strings.HasPrefix(route, "GET "+repo+"/actions/runs/"):
		ran := func(conclusion, label string, minutes int) map[string]any {
			at := time.Date(2026, 11, 1, 8, 0, 0, 0, time.UTC)
			return map[string]any{"name": "mac", "conclusion": conclusion, "labels": []string{label},
				"started_at": at, "completed_at": at.Add(time.Duration(minutes) * time.Minute)}
		}
		minutes := map[string]int{"1": 9, "2": 1, "3": 2}[strings.Split(route, "/")[5]]
		return reply(map[string]any{"jobs": []any{
			ran("success", "macos-latest", minutes), ran("success", "self-hosted", 30), ran("failure", "macos-latest", 30), ran("skipped", "macos-latest", 0)}})
	case route == "GET "+repo+"/git/ref/heads/main":
		return reply(map[string]any{"object": map[string]string{"sha": "c0"}})
	case route == "GET "+repo+"/contents/.github/workflows":
		var list []map[string]string
		for name := range g.files {
			list = append(list, map[string]string{"name": name, "type": "file"})
		}
		return reply(list)
	case strings.HasPrefix(route, "GET "+repo+"/contents/.github/workflows/"):
		text := g.files[strings.TrimPrefix(route, "GET "+repo+"/contents/.github/workflows/")]
		return reply(map[string]string{"type": "file", "encoding": "base64", "content": base64.StdEncoding.EncodeToString([]byte(text))})
	case route == "POST "+repo+"/git/trees":
		data, _ := json.Marshal(sent)
		var tree struct {
			Base string `json:"base_tree"`
			Tree []struct{ Path, Content string }
		}
		_ = json.Unmarshal(data, &tree)
		if tree.Base != "c0" {
			g.t.Errorf("tree is based on %q", tree.Base)
		}
		g.tree = map[string]string{}
		for _, e := range tree.Tree {
			g.tree[e.Path] = e.Content
		}
		return reply(map[string]string{"sha": "t1"})
	case route == "POST "+repo+"/git/commits":
		return reply(map[string]string{"sha": "c1"})
	case route == "POST "+repo+"/git/refs":
		if g.branches[sent["ref"].(string)] {
			return &github.Error{Status: 422, Message: "Reference already exists"}
		}
		return nil
	case route == "POST "+repo+"/pulls":
		g.pr = sent
		return reply(map[string]string{"html_url": "https://github.com/me/app/pull/1"})
	}
	return &github.Error{Status: http.StatusNotFound, Message: call}
}

func (g *fakeGitHub) called(prefix string) bool {
	for _, c := range g.calls {
		if strings.HasPrefix(c, prefix) {
			return true
		}
	}
	return false
}

func macRunner(id int64, name string) github.Runner {
	var r github.Runner
	data := fmt.Sprintf(`{"id":%d,"name":%q,"status":"online","labels":[{"name":"self-hosted"},{"name":"macOS"},{"name":"ARM64"},{"name":"extra"}]}`, id, name)
	if err := json.Unmarshal([]byte(data), &r); err != nil {
		panic(err)
	}
	return r
}

// fakeRunner is an archive whose scripts behave like GitHub's.
func fakeRunner(t *testing.T) []byte {
	t.Helper()
	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gz)
	for name, text := range map[string]string{
		"config.sh": `#!/bin/bash
[ "$ACTIONS_RUNNER_INPUT_TOKEN" = secret-token ] || { echo "bad token"; exit 1; }
[[ "$*" != *secret-token* ]] || { echo "token on the command line"; exit 1; }
n=${PWD##*/runner}; n=${n#-}
printf '\xef\xbb\xbf{"agentId": %d, "agentName": "%s", "gitHubUrl": "%s"}' $((41 + ${n:-1})) "$5" "$3" > .runner
`,
		"svc.sh": `#!/bin/bash
plist="$HOME/Library/LaunchAgents/actions.runner.me-app.${PWD##*/}.plist"
case $1 in
install) mkdir -p "$(dirname "$plist")"; touch "$plist"; echo "$plist" > .service;;
start) touch started;;
uninstall) rm "$plist" .service;;
esac
`,
		"run.sh": `#!/bin/bash
# Wait in the background: bash can miss a Ctrl+C that arrives as a foreground command ends.
sleep 60 & child=$!
trap 'echo stopping; kill $child; exit 0' INT
echo "listening, secret=$SECRET"
touch ready
wait
`,
	} {
		if err := tw.WriteHeader(&tar.Header{Name: name, Mode: 0o755, Size: int64(len(text))}); err != nil {
			t.Fatal(err)
		}
		if _, err := tw.Write([]byte(text)); err != nil {
			t.Fatal(err)
		}
	}
	tw.Close()
	gz.Close()
	return buf.Bytes()
}

type fixture struct {
	command
	t    *testing.T
	gh   *fakeGitHub
	mac  *fakeMac
	ask  *fakeAsk
	path string
	home string
}

func start(t *testing.T, cfg *config.Config, answers map[string]any) fixture {
	t.Helper()
	home := t.TempDir()
	t.Setenv("HOME", home)
	archive := fakeRunner(t)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.Write(archive) }))
	t.Cleanup(srv.Close)
	sum := sha256.Sum256(archive)
	f := fixture{
		t: t, home: home, path: filepath.Join(home, "runintosh", "config.json"),
		gh: &fakeGitHub{
			t: t, download: srv.URL, sum: hex.EncodeToString(sum[:]), branches: map[string]bool{},
			files: map[string]string{"ci.yml": "on: push\njobs:\n  mac:\n    runs-on: macos-latest\n    steps: [{run: make}]\n  linux:\n    runs-on: ubuntu-latest\n    steps: [{run: make}]\n"},
		},
		mac: &fakeMac{}, ask: &fakeAsk{answers: answers},
	}
	f.command = command{
		ctx: context.Background(), dataDir: filepath.Join(home, "data"), gh: f.gh, mac: f.mac, ask: f.ask,
		isTTY: func() bool { return true }, out: &bytes.Buffer{}, testWait: 5 * time.Second,
	}
	if cfg != nil {
		if err := config.Save(f.path, *cfg); err != nil {
			t.Fatal(err)
		}
	}
	return f
}

func (f fixture) output() string { return f.out.(*bytes.Buffer).String() }

func (f fixture) installed() *runner.Runner {
	f.t.Helper()
	r, err := runner.Load(runner.Dir(f.dataDir, 1))
	if err != nil {
		f.t.Fatal(err)
	}
	return r
}

func (f fixture) run(do func([]string) error, args ...string) {
	f.t.Helper()
	if err := do(args); err != nil {
		f.t.Fatalf("%v\n%s", err, f.output())
	}
}

func direct(repo, startWhen string) *config.Config {
	return &config.Config{
		Uses: []string{config.UseRunner}, Device: config.DeviceDedicated, RunIn: config.RunDirect,
		Runner: &config.Runner{Repo: repo, Start: startWhen},
	}
}

func exists(path string) bool { _, err := os.Stat(path); return err == nil }

func TestSetupPicksRepoRegistersAndMovesJobs(t *testing.T) {
	cfg := direct("", config.StartLogin)
	cfg.KeepAwake = true
	f := start(t, cfg, nil)
	f.mac.noTools = true
	f.gh.branches["refs/heads/runintosh/Ana-s-Mac"] = true
	f.run(f.setup, "--config", f.path)

	r := f.installed()
	if r == nil || r.Repo != "me/app" || r.Name != "Ana-s-Mac" || r.ID != 42 || !r.HasService() || !exists(filepath.Join(r.Dir, "started")) {
		t.Fatalf("runner is %+v", r)
	}
	if saved, _ := config.Load(f.path); saved.Runner.Repo != "me/app" {
		t.Fatalf("the picked repository wasn't saved: %+v", saved.Runner)
	}
	if !f.mac.awake || f.mac.noTools || f.gh.closed == 0 {
		t.Fatal("expected keep-awake, developer tools and a log-out")
	}
	want := strings.Replace(f.gh.files["ci.yml"], "macos-latest", "[self-hosted, macOS, ARM64]", 1)
	if len(f.gh.tree) != 1 || f.gh.tree[".github/workflows/ci.yml"] != want {
		t.Fatalf("committed %q", f.gh.tree)
	}
	if f.gh.pr["head"] != "runintosh/Ana-s-Mac-2" || f.gh.pr["base"] != "main" || !strings.Contains(f.gh.pr["body"].(string), "these jobs wait") {
		t.Fatalf("pull request %v", f.gh.pr)
	}
	if len(f.gh.scopes) != 1 || f.gh.scopes[0] != github.ScopeWorkflow {
		t.Fatalf("scopes %v", f.gh.scopes)
	}
}

func TestSetupOffersOnlySafeRepos(t *testing.T) {
	f := start(t, direct("", config.StartManual), map[string]any{"Which repository": prompt.ErrAborted})
	if err := f.setup([]string{"--config", f.path}); !errors.Is(err, ErrCancelled) {
		t.Fatalf("got %v", err)
	}
	if len(f.ask.offered) != 1 || f.ask.offered[0].Value != "me/app" || f.installed() != nil || f.gh.closed == 0 {
		t.Fatalf("offered %v", f.ask.offered)
	}
}

func TestSetupTwiceKeepsTheRunnerAndAppliesNewChoices(t *testing.T) {
	f := start(t, direct("me/app", config.StartLogin), map[string]any{"Choose workflow": false})
	f.run(f.setup, "--config", f.path)
	if err := config.Save(f.path, *direct("me/app", config.StartManual)); err != nil {
		t.Fatal(err)
	}
	f.gh.calls = nil
	f.run(f.setup, "--config", f.path)
	if f.gh.called("POST") || f.installed().HasService() {
		t.Fatal("expected the same runner without its login item")
	}
	if err := config.Save(f.path, *direct("me/other", config.StartManual)); err != nil {
		t.Fatal(err)
	}
	if err := f.setup([]string{"--config", f.path}); err == nil || !strings.Contains(err.Error(), "already runs jobs for me/app") {
		t.Fatalf("got %v", err)
	}
}

func TestSetupRefuses(t *testing.T) {
	vm := direct("me/app", config.StartLogin)
	vm.RunIn = config.RunLinuxVM
	for name, tc := range map[string]struct {
		cfg    *config.Config
		change func(fixture)
		args   []string
		want   string
	}{
		"no choices":      {nil, nil, nil, "runintosh init"},
		"linux vm":        {vm, nil, nil, "nothing to set up"},
		"now public":      {direct("me/app", config.StartLogin), func(f fixture) { f.gh.public = true }, nil, "is public"},
		"tampered runner": {direct("me/app", config.StartLogin), func(f fixture) { f.gh.sum = strings.Repeat("0", 64) }, nil, "checksum"},
		"not logged in":   {direct("me/app", config.StartLogin), nil, []string{"--yes"}, "logged in"},
	} {
		t.Run(name, func(t *testing.T) {
			f := start(t, tc.cfg, nil)
			if tc.change != nil {
				tc.change(f)
			}
			err := f.setup(append(tc.args, "--config", f.path))
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("got %v, want %q", err, tc.want)
			}
			if f.installed() != nil || f.gh.called("POST") {
				t.Fatal("a runner was registered")
			}
		})
	}
}

func TestDecliningChangesNothing(t *testing.T) {
	f := start(t, direct("me/app", config.StartLogin), map[string]any{"Set up this Mac": false})
	f.run(f.setup, "--config", f.path)
	if exists(f.dataDir) || len(f.gh.calls) != 0 || f.gh.logins != 0 {
		t.Fatal("something was changed")
	}

	f = start(t, direct("me/app", config.StartLogin), map[string]any{"Open a pull": false})
	f.run(f.setup, "--config", f.path)
	if f.gh.called("POST repos/me/app/git") || f.gh.called("POST repos/me/app/pulls") || len(f.gh.scopes) != 0 {
		t.Fatal("GitHub was changed")
	}
}

func setUp(t *testing.T, answers map[string]any) fixture {
	cfg := direct("me/app", config.StartLogin)
	cfg.KeepAwake = true
	f := start(t, cfg, answers)
	f.gh.user = "me"
	f.run(f.setup, "--yes", "--config", f.path)
	return f
}

func TestResetUndoesSetup(t *testing.T) {
	f := setUp(t, map[string]any{"Remove the runner": true})
	f.run(f.reset, "--config", f.path)
	agents, _ := os.ReadDir(filepath.Join(f.home, "Library", "LaunchAgents"))
	if !f.gh.called("DELETE repos/me/app/actions/runners/42") || len(agents) != 0 || f.mac.awake || exists(f.dataDir) || exists(filepath.Dir(f.path)) {
		t.Fatalf("left behind: %v\n%s", agents, f.output())
	}
}

func TestResetStopsBeforeTouchingTheMac(t *testing.T) {
	f := setUp(t, nil)
	f.gh.runners[0].Busy = true
	err := f.reset([]string{"--yes", "--config", f.path})
	if err == nil || !strings.Contains(err.Error(), "running a job") || !f.installed().HasService() || !f.mac.awake || !exists(f.path) {
		t.Fatalf("got %v", err)
	}
	f.gh.calls = nil
	f.run(f.reset, "--yes", "--skip-github", "--config", f.path)
	if len(f.gh.calls) != 0 || exists(f.dataDir) || exists(f.path) {
		t.Fatal("expected a reset of this Mac only")
	}
}

func names(f fixture) string {
	f.t.Helper()
	all, err := runner.LoadAll(f.dataDir)
	if err != nil {
		f.t.Fatal(err)
	}
	var out []string
	for _, r := range all {
		out = append(out, r.Name)
	}
	return strings.Join(out, " ")
}

func TestJobsAtOnceAddsAndRemovesRunners(t *testing.T) {
	// A config from v0.2.1 doesn't mention the number.
	f := setUp(t, map[string]any{"Choose workflow": false, "Remove the runners": true})
	if names(f) != "Ana-s-Mac" {
		t.Fatalf("got %s", names(f))
	}
	want := func(n int) error {
		cfg := direct("me/app", config.StartLogin)
		cfg.Runner.Jobs = n
		if err := config.Save(f.path, *cfg); err != nil {
			t.Fatal(err)
		}
		return f.setup([]string{"--config", f.path})
	}
	if err := want(3); err != nil || names(f) != "Ana-s-Mac Ana-s-Mac-2 Ana-s-Mac-3" || len(f.gh.runners) != 3 {
		t.Fatalf("got %s, %v", names(f), err)
	}
	// A busy runner stops the removal before any runner is touched.
	f.gh.runners[2].Busy = true
	if err := want(1); err == nil || !strings.Contains(err.Error(), "running a job") || len(f.gh.runners) != 3 {
		t.Fatalf("got %v", err)
	}
	f.gh.runners[2].Busy = false
	if err := want(2); err != nil || names(f) != "Ana-s-Mac Ana-s-Mac-2" || len(f.gh.runners) != 2 {
		t.Fatalf("got %s, %v", names(f), err)
	}
	agents := func() int {
		list, _ := os.ReadDir(filepath.Join(f.home, "Library", "LaunchAgents"))
		return len(list)
	}
	if agents() != 2 {
		t.Fatalf("%d login items", agents())
	}
	f.run(f.reset, "--config", f.path)
	if len(f.gh.runners) != 0 || agents() != 0 || exists(f.dataDir) {
		t.Fatalf("left behind:\n%s", f.output())
	}
}

func TestStartRunsEveryRunnerUntilStopped(t *testing.T) {
	cfg := direct("me/app", config.StartManual)
	cfg.Runner.Jobs = 2
	f := start(t, cfg, map[string]any{"Choose workflow": false})
	f.run(f.setup, "--config", f.path)
	t.Setenv("SECRET", "leaked")
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	f.ctx = ctx
	go func() {
		for ctx.Err() == nil && !(exists(filepath.Join(runner.Dir(f.dataDir, 1), "ready")) && exists(filepath.Join(runner.Dir(f.dataDir, 2), "ready"))) {
			time.Sleep(20 * time.Millisecond)
		}
		cancel()
	}()
	f.run(f.command.start)
	for _, want := range []string{"[Ana-s-Mac] listening, secret=\n", "[Ana-s-Mac-2] listening, secret=\n", "[Ana-s-Mac] stopping", "[Ana-s-Mac-2] stopping"} {
		if !strings.Contains(f.output(), want) {
			t.Errorf("missing %q in:\n%s", want, f.output())
		}
	}
}
