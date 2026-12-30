package initcmd

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/calinbogdan/runintosh/internal/config"
	"github.com/calinbogdan/runintosh/internal/host"
	"github.com/calinbogdan/runintosh/internal/prompt"
)

var mini = host.Info{MacOSMajor: 26, CPUs: 10, MemoryGB: 16, FileVaultOn: true, Virtualization: true}

// script answers questions by title prefix; anything unscripted keeps its default.
type script struct {
	t       *testing.T
	answers map[string]any
	asked   []string
}

func (s *script) answer(title string) (any, error) {
	s.asked = append(s.asked, title)
	for prefix, a := range s.answers {
		if strings.HasPrefix(title, prefix) {
			if err, ok := a.(error); ok {
				return nil, err
			}
			return a, nil
		}
	}
	return nil, nil
}

func (s *script) Multi(title string, _ []prompt.Option, cur []string) ([]string, error) {
	a, err := s.answer(title)
	if a != nil {
		cur = a.([]string)
	}
	return cur, err
}

func (s *script) Choose(title, _ string, _ []prompt.Option, cur string) (string, error) {
	a, err := s.answer(title)
	if a != nil {
		cur = a.(string)
	}
	return cur, err
}

func (s *script) Text(title, _, cur string, validate func(string) error) (string, error) {
	a, err := s.answer(title)
	if err != nil {
		return "", err
	}
	if a != nil {
		cur = a.(string)
	}
	return cur, validate(cur)
}

// Secret is scripted like Text: it only differs in what the terminal shows.
func (s *script) Secret(title, help, cur string, validate func(string) error) (string, error) {
	return s.Text(title, help, cur, validate)
}

func (s *script) Confirm(title, _ string, cur bool) (bool, error) {
	a, err := s.answer(title)
	if a != nil {
		cur = a.(bool)
	}
	return cur, err
}

func (s *script) wasAsked(prefix string) bool {
	for _, a := range s.asked {
		if strings.HasPrefix(a, prefix) {
			return true
		}
	}
	return false
}

func start(t *testing.T, h host.Info, answers map[string]any) (command, *script, string) {
	t.Helper()
	s := &script{t: t, answers: answers}
	return command{
		host: h, ask: s, out: &bytes.Buffer{},
		isTTY:    func() bool { return true },
		isPublic: func(r string) (bool, error) { return strings.HasPrefix(r, "public/"), nil },
		setUp:    func(string, bool) error { return nil },
	}, s, filepath.Join(t.TempDir(), "sub", "config.json")
}

func load(t *testing.T, path string) config.Config {
	t.Helper()
	c, err := config.Load(path)
	if err != nil {
		t.Fatal(err)
	}
	return c
}

func notSaved(t *testing.T, path string) {
	t.Helper()
	if _, err := os.Stat(path); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("config was written: %v", err)
	}
}

func TestDedicatedRunnerInVM(t *testing.T) {
	c, s, path := start(t, mini, map[string]any{
		"What do you":    []string{config.UseRunner},
		"What kind":      config.DeviceDedicated,
		"Which GitHub":   "me/app",
		"When should":    config.StartBoot,
		"Where should":   config.RunLinuxVM,
		"How many cores": "6",
		"How many GB":    "8",
	})
	if err := c.run([]string{"--config", path}); err != nil {
		t.Fatal(err)
	}
	got := load(t, path)
	if *got.Runner != (config.Runner{Repo: "me/app", Start: config.StartBoot, Jobs: 1}) ||
		*got.VM != (config.VM{CPUs: 6, MemoryGB: 8}) || !got.KeepAwake {
		t.Fatalf("got %+v runner %+v vm %+v", got, got.Runner, got.VM)
	}
	if !s.wasAsked("Stop this Mac") || !strings.Contains(c.out.(*bytes.Buffer).String(), "FileVault is on.") {
		t.Fatal("expected the sleep question and the FileVault warning")
	}
}

func TestPersonalSandcastleSkipsIrrelevantQuestions(t *testing.T) {
	c, s, path := start(t, mini, map[string]any{
		"What do you": []string{config.UseSandcastle},
		"What kind":   config.DevicePersonal,
	})
	if err := c.run([]string{"--config", path}); err != nil {
		t.Fatal(err)
	}
	got := load(t, path)
	if got.Runner != nil || got.VM != nil || got.KeepAwake || got.RunIn != config.RunDirect {
		t.Fatalf("got %+v", got)
	}
	for _, q := range []string{"Which GitHub", "When should", "How many", "Stop this Mac"} {
		if s.wasAsked(q) {
			t.Errorf("should not ask %q", q)
		}
	}
}

func TestVMNotOfferedWhereUnsupported(t *testing.T) {
	for name, change := range map[string]func(*host.Info){
		"macOS 15":          func(h *host.Info) { h.MacOSMajor = 15 },
		"no virtualization": func(h *host.Info) { h.Virtualization = false },
	} {
		t.Run(name, func(t *testing.T) {
			h := mini
			change(&h)
			c, s, path := start(t, h, map[string]any{
				"What do you": []string{config.UseSandcastle}, "What kind": config.DevicePersonal,
			})
			if err := c.run([]string{"--config", path}); err != nil {
				t.Fatal(err)
			}
			if s.wasAsked("Where should") || load(t, path).RunIn != config.RunDirect {
				t.Fatal("VM was offered")
			}
		})
	}
}

func TestChangingDeviceResetsItsAnswers(t *testing.T) {
	c, _, path := start(t, mini, map[string]any{"What kind": config.DevicePersonal})
	if err := c.run([]string{"--yes", "--config", path, "--use", "runner", "--device", "dedicated", "--repo", "me/app", "--start", "boot", "--keep-awake"}); err != nil {
		t.Fatal(err)
	}
	if err := c.run([]string{"--config", path}); err != nil {
		t.Fatal(err)
	}
	got := load(t, path)
	if got.Runner.Start != config.StartManual || got.KeepAwake || got.Runner.Repo != "me/app" {
		t.Fatalf("got %+v runner %+v", got, got.Runner)
	}
}

func TestCancelSavesNothing(t *testing.T) {
	for name, answers := range map[string]map[string]any{
		"ctrl-c":   {"What do you": prompt.ErrAborted},
		"declined": {"What do you": []string{config.UseSandcastle}, "What kind": config.DevicePersonal, "Save": false},
	} {
		t.Run(name, func(t *testing.T) {
			c, _, path := start(t, mini, answers)
			if err := c.run([]string{"--config", path}); !errors.Is(err, ErrCancelled) {
				t.Fatalf("got %v", err)
			}
			notSaved(t, path)
		})
	}
}

func TestRejected(t *testing.T) {
	runner := []string{"--yes", "--use", "runner", "--device", "personal"}
	for name, tc := range map[string]struct {
		args []string
		want string
	}{
		"public repo":       {append(runner[:5:5], "--repo", "public/x"), "is public"},
		"missing repo":      {runner, "needs --repo"},
		"no jobs":           {append(runner[:5:5], "--repo", "me/app", "--jobs", "0"), "between 1 and 10"},
		"unknown use":       {[]string{"--yes", "--use", "toaster", "--device", "personal"}, "use must be"},
		"no use":            {[]string{"--yes", "--device", "personal"}, "at least one use"},
		"too many cores":    {[]string{"--yes", "--use", "sandcastle", "--device", "personal", "--run-in", "linux-vm", "--cpus", "11"}, "between 1 and 10"},
		"too much memory":   {[]string{"--yes", "--use", "sandcastle", "--device", "personal", "--run-in", "linux-vm", "--memory", "13"}, "between 2 and 12"},
		"limits without VM": {[]string{"--yes", "--use", "sandcastle", "--device", "personal", "--cpus", "2"}, "need --run-in linux-vm"},
	} {
		t.Run(name, func(t *testing.T) {
			c, _, path := start(t, mini, nil)
			err := c.run(append(tc.args, "--config", path))
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("got %v, want %q", err, tc.want)
			}
			notSaved(t, path)
		})
	}
}

func TestPublicRepoAllowedExplicitly(t *testing.T) {
	c, _, path := start(t, mini, nil)
	if err := c.run([]string{"--yes", "--config", path, "--use", "runner", "--device", "personal", "--repo", "public/x", "--allow-public-repo"}); err != nil {
		t.Fatal(err)
	}
}

func TestSetUpIsOfferedOnlyWhenPossible(t *testing.T) {
	runner := map[string]any{"What do you": []string{config.UseRunner}, "What kind": config.DevicePersonal}
	with := func(k string, v any) map[string]any {
		m := map[string]any{k: v}
		for k, v := range runner {
			m[k] = v
		}
		return m
	}
	for name, tc := range map[string]struct {
		answers map[string]any
		want    bool
	}{
		"direct runner, repo picked later": {runner, true},
		"runner in a VM":                   {with("Where should", config.RunLinuxVM), false},
		"sandcastle only":                  {map[string]any{"What do you": []string{config.UseSandcastle}, "What kind": config.DevicePersonal}, false},
	} {
		t.Run(name, func(t *testing.T) {
			c, _, path := start(t, mini, tc.answers)
			called := false
			c.setUp = func(p string, _ bool) error { called = p == path; return nil }
			if err := c.run([]string{"--config", path}); err != nil {
				t.Fatal(err)
			}
			if called != tc.want {
				t.Fatalf("setup offered: %v, want %v", called, tc.want)
			}
		})
	}
}

func TestJobsAtOnce(t *testing.T) {
	c, s, path := start(t, mini, map[string]any{
		"What do you": []string{config.UseRunner}, "What kind": config.DevicePersonal, "How many jobs": "3",
	})
	if err := c.run([]string{"--config", path}); err != nil {
		t.Fatal(err)
	}
	if got := load(t, path).Runner.Jobs; got != 3 {
		t.Fatalf("got %d", got)
	}
	// Later runs keep the answer as the default.
	delete(s.answers, "How many jobs")
	if err := c.run([]string{"--config", path}); err != nil {
		t.Fatal(err)
	}
	if got := load(t, path).Runner.Jobs; got != 3 {
		t.Fatalf("got %d", got)
	}
}
