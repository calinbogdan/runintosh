// Package setup implements the commands that act on the choices saved by
// `runintosh init`: setup, workflows, start and reset.
package setup

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strings"
	"time"

	"github.com/calinbogdan/runintosh/internal/config"
	"github.com/calinbogdan/runintosh/internal/download"
	"github.com/calinbogdan/runintosh/internal/github"
	"github.com/calinbogdan/runintosh/internal/prompt"
	"github.com/calinbogdan/runintosh/internal/runner"
)

// ErrCancelled means the user backed out before anything was changed.
var ErrCancelled = errors.New("cancelled; nothing was changed")

// gitHub is the part of github.Client the commands use.
type gitHub interface {
	github.API
	User() (string, error)
	LogIn(scopes ...string) error
	KeptLogin() bool
	Close()
}

// mac holds the calls that affect or read this Mac outside our own folders.
type mac interface {
	Hostname() string
	HasDeveloperTools() bool
	InstallDeveloperTools() error
	AutoLoginUser() string
	OpenLoginSettings()
	KeepAwake(on bool) error
	KeepsAwake() bool
	// RecordJobs adds or removes the login item that records finished jobs.
	RecordJobs(on bool) error
	// Report (re)starts the login item that sends metrics, using the choices in
	// this config file. With "" it removes it.
	Report(configPath string) error
	Reporting() bool
}

type command struct {
	ctx     context.Context
	dataDir string
	gh      gitHub
	mac     mac
	ask     prompt.Prompter
	isTTY   func() bool
	out     io.Writer
	// onlineWait is how long to wait for the runner to reach GitHub.
	onlineWait time.Duration
	// testWait is how long the test reading of the metrics may take.
	testWait time.Duration
	version  string // of the running program
}

func newCommand(ctx context.Context, out io.Writer) (command, error) {
	if runtime.GOOS != "darwin" {
		return command{}, errors.New("runintosh only runs on macOS")
	}
	dir, err := config.DataDir()
	if err != nil {
		return command{}, err
	}
	return command{
		ctx: ctx, dataDir: dir, gh: github.New(ctx, dir, out), mac: thisMac{dataDir: dir},
		ask: prompt.Terminal{}, isTTY: prompt.IsTTY, out: out, onlineWait: 45 * time.Second, testWait: 8 * time.Second,
	}, nil
}

// Run executes `runintosh setup` with the arguments after "setup".
func Run(ctx context.Context, args []string, version string, out io.Writer) error {
	c, err := newCommand(ctx, out)
	if err != nil {
		return err
	}
	c.version = version
	return c.setup(args)
}

func (c command) printf(format string, args ...any) { fmt.Fprintf(c.out, format+"\n", args...) }

// confirm asks a yes/no question. Backing out counts as no.
func (c command) confirm(title, help string, current bool) (bool, error) {
	ok, err := c.ask.Confirm(title, help, current)
	if errors.Is(err, prompt.ErrAborted) {
		return false, nil
	}
	return ok, err
}

func (c command) setup(args []string) error {
	fs := flag.NewFlagSet("runintosh setup", flag.ContinueOnError)
	fs.SetOutput(c.out)
	fs.Usage = func() {
		c.printf("Set up this Mac the way you chose in init. Safe to run again.\n\nUsage: runintosh setup [flags]\n\nFlags:")
		fs.PrintDefaults()
	}
	path := fs.String("config", "", "config `file` (default ~/.config/runintosh/config.json)")
	allowPublic := fs.Bool("allow-public-repo", false, "allow a public repository, whose pull requests may run code on this Mac")
	yes := fs.Bool("yes", false, "don't ask anything; needs gh to be logged in already")
	if err := parse(fs, args, path); err != nil {
		return err
	}
	if !*yes && !c.isTTY() {
		return errors.New("setup needs a terminal; pass --yes to run it without questions")
	}
	cfg, err := config.Load(*path)
	if errors.Is(err, os.ErrNotExist) {
		return errors.New("choose what this Mac is for first: runintosh init")
	}
	if err != nil {
		return err
	}
	if why := cfg.NotYet(); why != "" {
		c.printf("%s", why)
	}
	if !cfg.CanSetUp() && !c.mac.KeepsAwake() && !c.mac.Reporting() {
		return errors.New("nothing to set up")
	}

	current, err := runner.LoadAll(c.dataDir)
	if err != nil {
		return err
	}
	for _, r := range current {
		if !cfg.RunnerHere() || cfg.Runner.Repo != "" && !strings.EqualFold(r.Repo, cfg.Runner.Repo) {
			return fmt.Errorf("this Mac already runs jobs for %s. Remove that runner with: runintosh reset", r.Repo)
		}
		cfg.Runner.Repo = r.Repo
	}

	c.plan(cfg, current)
	if !*yes {
		ok, err := c.confirm("Set up this Mac now?", "", true)
		if err != nil {
			return err
		}
		if !ok {
			c.printf("Nothing was changed. To set it up later, run: runintosh setup")
			return nil
		}
	}

	defer c.gh.Close()
	if cfg.RunnerHere() {
		if current, err = c.setUpRunners(&cfg, *path, current, *allowPublic, *yes); err != nil {
			return err
		}
		c.learnUnknown(cfg.Runner.Repo)
		if err := c.mac.RecordJobs(cfg.Runner.Start != config.StartManual); err != nil {
			return fmt.Errorf("changing whether a login item records jobs: %w", err)
		}
	}
	if cfg.KeepAwake != c.mac.KeepsAwake() {
		if err := c.mac.KeepAwake(cfg.KeepAwake); err != nil {
			return fmt.Errorf("changing whether this Mac sleeps: %w", err)
		}
	}
	if cfg.KeepAwake {
		c.printf("✓ This Mac stays awake while it is plugged in and you are logged in")
	}
	if err := c.setUpReporter(cfg, *path); err != nil {
		return err
	}
	if len(current) == 0 {
		return nil
	}
	c.afterRunner(cfg)

	if *yes {
		c.printf("\nTo move workflow jobs to this Mac, run: runintosh workflows")
		return nil
	}
	ok, err := c.confirm("Choose workflow jobs to move to this Mac now?", "You review the changes first, and they go into a pull request.", true)
	if err != nil {
		return err
	}
	if !ok {
		c.printf("To do that later, run: runintosh workflows")
		return nil
	}
	if err := c.moveJobs(current, *allowPublic); err != nil {
		if errors.Is(err, ErrCancelled) {
			c.printf("No workflows were changed. To choose later, run: runintosh workflows")
			return nil
		}
		return fmt.Errorf("the runner is set up, but its workflows weren't changed: %w", err)
	}
	return nil
}

func (c command) plan(cfg config.Config, current []*runner.Runner) {
	c.printf("\nrunintosh will:")
	if cfg.RunnerHere() {
		repo := cfg.Runner.Repo
		if repo == "" {
			repo = "a private repository you pick"
		}
		want := cfg.Runner.Count()
		if len(current) > 0 {
			c.printf("  • keep %s already registered for %s", runners(min(len(current), want)), repo)
		} else {
			c.printf("  • log in to GitHub in your browser, unless you already are")
		}
		if more := want - len(current); more > 0 {
			c.printf("  • download GitHub's runner and register %s for %s", runners(more), repo)
		} else if more < 0 {
			c.printf("  • remove %s, including any files their jobs left", runners(-more))
		}
		if want > 1 {
			c.printf("    Each runner takes one job at a time, so up to %d jobs run at once.", want)
		}
		if cfg.Runner.Start == config.StartManual {
			c.printf("  • leave starting to you")
		} else {
			c.printf("  • start now and whenever you log in to this Mac")
			c.printf("  • add a login item that records finished jobs every hour, to show what they'd cost on GitHub")
		}
	}
	if cfg.KeepAwake {
		c.printf("  • keep this Mac awake while it is plugged in and you are logged in")
	}
	if sendsMetrics(cfg) {
		c.printf("  • add a login item that will send how busy this Mac and its runners are, and its free disk space, to %s", config.Redacted(cfg.Metrics.Endpoint))
	} else if c.mac.Reporting() {
		c.printf("  • stop sending metrics, and remove that login item and its key")
	}
	if cfg.RunnerHere() {
		c.printf("\nJobs run as you, so they can read your files. Only use a repository whose contributors you trust.")
	}
	c.printf("To undo all of it, run: runintosh reset\n")
}

func runners(n int) string {
	if n == 1 {
		return "1 runner"
	}
	return fmt.Sprintf("%d runners", n)
}

func (c command) setUpRunners(cfg *config.Config, path string, current []*runner.Runner, allowPublic, yes bool) ([]*runner.Runner, error) {
	// First, because gh looks for Git, and without the tools that opens Apple's installer.
	if err := c.developerTools(yes); err != nil {
		return nil, err
	}
	if err := c.logIn(yes); err != nil {
		return nil, err
	}
	if cfg.Runner.Repo == "" {
		if yes {
			return nil, errors.New("choose a repository first: runintosh init --repo owner/name")
		}
		repo, err := c.pickRepo()
		if err != nil {
			return nil, err
		}
		cfg.Runner.Repo = repo
		if err := config.Save(path, *cfg); err != nil {
			return nil, err
		}
	}
	if err := c.checkRepo(cfg.Runner.Repo, allowPublic); err != nil {
		return nil, err
	}
	for _, r := range current {
		if r.Running() && !r.HasService() {
			return nil, errors.New("the runner is running in another window; stop it there with Ctrl+C, then run setup again")
		}
		// Someone may have removed it on GitHub, where it would never get a job.
		if _, err := c.onGitHub(r); err != nil {
			return nil, err
		}
	}

	if want := cfg.Runner.Count(); len(current) > want {
		extra := current[want:]
		if err := c.unregister(extra); err != nil {
			return nil, err
		}
		c.record() // their logs go with them
		for _, r := range extra {
			if err := c.removeFromMac(r); err != nil {
				return nil, err
			}
			c.printf("✓ Removed the runner %s", r.Name)
		}
		current = current[:want]
	} else if len(current) < want {
		added, err := c.register(cfg.Runner.Repo, want-len(current))
		if err != nil {
			return nil, err
		}
		current = append(current, added...)
	}

	for _, r := range current {
		if cfg.Runner.Start == config.StartManual {
			if err := r.RemoveService(c.ctx); err != nil {
				return nil, err
			}
		} else if err := r.AddService(c.ctx); err != nil {
			return nil, err
		}
	}
	if cfg.Runner.Start == config.StartManual {
		return current, nil
	}
	c.printf("Waiting to connect to GitHub...")
	for _, r := range current {
		if err := c.waitOnline(r); err != nil {
			return nil, err
		}
	}
	c.printf("✓ %s online and ready for jobs", runners(len(current)))
	return current, nil
}

func (c command) developerTools(yes bool) error {
	if c.mac.HasDeveloperTools() {
		return nil
	}
	c.printf("This Mac doesn't have Apple's command line developer tools. Most jobs need them, for Git at least.")
	if yes {
		return errors.New("install the tools first: xcode-select --install")
	}
	if err := c.mac.InstallDeveloperTools(); err != nil {
		return fmt.Errorf("opening Apple's installer: %w", err)
	}
	for {
		ok, err := c.confirm("Has Apple's installer finished?", "It opened in a separate window. Choose No to stop here.", true)
		if err != nil {
			return err
		}
		if !ok {
			return errors.New("run setup again once Apple's installer has finished: runintosh setup")
		}
		if c.mac.HasDeveloperTools() {
			return nil
		}
		c.printf("The tools aren't there yet.")
	}
}

func (c command) logIn(yes bool, scopes ...string) error {
	user, err := c.gh.User()
	if err != nil {
		return err
	}
	if user == "" && yes {
		return errors.New("--yes needs you to be logged in to GitHub already: gh auth login")
	}
	if err := c.gh.LogIn(scopes...); err != nil {
		return err
	}
	if user == "" {
		if user, err = c.gh.User(); err != nil {
			return err
		}
	}
	c.printf("✓ Logged in to GitHub as %s", user)
	return nil
}

func (c command) pickRepo() (string, error) {
	repos, err := github.RunnerRepos(c.gh)
	if err != nil {
		return "", err
	}
	if len(repos) == 0 {
		return "", errors.New("you aren't an admin of any private repository; create one on GitHub, then run setup again")
	}
	opts := make([]prompt.Option, len(repos))
	for i, r := range repos {
		opts[i] = prompt.Option{Label: r, Value: r}
	}
	repo, err := c.ask.Choose("Which repository should this Mac run jobs for?", "Your private repositories, most recently used first. Press / to search.", opts, repos[0])
	if errors.Is(err, prompt.ErrAborted) {
		return "", ErrCancelled
	}
	return repo, err
}

// checkRepo looks at the repository as it is now: it may have become public
// since it was chosen.
func (c command) checkRepo(name string, allowPublic bool) error {
	repo, err := github.GetRepo(c.gh, name)
	if err != nil {
		return err
	}
	if !repo.Private && !allowPublic {
		return fmt.Errorf("%s is public, so a stranger's pull request could run code on this Mac. Use a private repository, or pass --allow-public-repo", name)
	}
	if !repo.Permissions.Admin {
		return fmt.Errorf("you need to be an admin of %s to manage its runners", name)
	}
	if repo.Archived {
		return fmt.Errorf("%s is archived, so it can't run jobs", name)
	}
	return nil
}

var notNameSafe = regexp.MustCompile(`[^A-Za-z0-9._-]+`)

// register adds n runners for the repository, in the first free folders.
func (c command) register(repo string, n int) ([]*runner.Runner, error) {
	type release struct {
		OS           string
		Architecture string
		URL          string `json:"download_url"`
		SHA256       string `json:"sha256_checksum"`
	}
	var downloads []release
	if err := c.gh.API("GET", "repos/"+repo+"/actions/runners/downloads", nil, &downloads); err != nil {
		return nil, err
	}
	i := slices.IndexFunc(downloads, func(d release) bool {
		return d.OS == "osx" && d.Architecture == "arm64" && d.SHA256 != ""
	})
	if i < 0 {
		return nil, errors.New("GitHub has no runner download for this Mac")
	}
	c.printf("Downloading GitHub's runner...")
	if err := os.MkdirAll(c.dataDir, 0o700); err != nil {
		return nil, err
	}
	archive := filepath.Join(c.dataDir, "runner.tar.gz")
	defer os.Remove(archive)
	if err := download.File(c.ctx, downloads[i].URL, downloads[i].SHA256, archive); err != nil {
		return nil, err
	}

	existing, err := github.Runners(c.gh, repo)
	if err != nil {
		return nil, err
	}
	taken := map[string]bool{}
	for _, r := range existing {
		taken[strings.ToLower(r.Name)] = true
	}
	base := strings.Trim(notNameSafe.ReplaceAllString(c.mac.Hostname(), "-"), "-")
	if base == "" {
		base = "mac"
	}
	base = base[:min(len(base), 50)]

	var added []*runner.Runner
	for slot := 1; len(added) < n; slot++ {
		dir := runner.Dir(c.dataDir, slot)
		if r, err := runner.Load(dir); err != nil {
			return nil, err
		} else if r != nil {
			continue
		}
		name := base
		for i := 2; taken[strings.ToLower(name)]; i++ {
			name = fmt.Sprintf("%s-%d", base, i)
		}
		taken[strings.ToLower(name)] = true
		if err := runner.Install(c.ctx, archive, dir); err != nil {
			return nil, err
		}
		// Tokens last an hour, so ask only now.
		var token struct{ Token string }
		if err := c.gh.API("POST", "repos/"+repo+"/actions/runners/registration-token", nil, &token); err != nil {
			return nil, err
		}
		r, err := runner.Register(c.ctx, dir, repo, token.Token, name)
		if err != nil {
			return nil, err
		}
		c.printf("✓ Registered the runner %s for %s", r.Name, r.Repo)
		added = append(added, r)
	}
	return added, nil
}

// onGitHub finds this Mac's runner on GitHub.
func (c command) onGitHub(r *runner.Runner) (github.Runner, error) {
	all, err := github.Runners(c.gh, r.Repo)
	if err != nil {
		return github.Runner{}, err
	}
	for _, got := range all {
		if got.ID == r.ID || r.ID == 0 && got.Name == r.Name {
			return got, nil
		}
	}
	return github.Runner{}, fmt.Errorf("GitHub no longer lists the runner %s for %s. Start again with: runintosh reset", r.Name, r.Repo)
}

func (c command) waitOnline(r *runner.Runner) error {
	deadline := time.Now().Add(c.onlineWait)
	for {
		got, err := c.onGitHub(r)
		if err != nil {
			return err
		}
		if got.Status == "online" {
			return nil
		}
		if time.Now().After(deadline) {
			return fmt.Errorf("the runner was started but hasn't connected to GitHub. Its logs are in %s", filepath.Join(r.Dir, "_diag"))
		}
		select {
		case <-c.ctx.Done():
			return c.ctx.Err()
		case <-time.After(3 * time.Second):
		}
	}
}

// afterRunner explains what is left for the user to do or know.
func (c command) afterRunner(cfg config.Config) {
	if cfg.Runner.Start == config.StartManual {
		c.printf("To start the runner, run: runintosh start")
	}
	if cfg.Runner.Start == config.StartBoot && c.mac.AutoLoginUser() == "" {
		c.printf("\nOne step is left for you: automatic login, which needs your password.")
		c.printf("In System Settings > Users & Groups, set \"Automatically log in as\" to your account.")
		c.printf("If it's greyed out, turn off FileVault first. Until then, the runner starts when you log in.")
		c.mac.OpenLoginSettings()
	}
	if c.gh.KeptLogin() {
		c.printf("You were already logged in to gh, so jobs on this Mac could use that login too.")
	}
}

// parse reads the flags and fills in the default config path.
func parse(fs *flag.FlagSet, args []string, path *string) error {
	if err := fs.Parse(args); err != nil {
		return err
	}
	if fs.NArg() > 0 {
		return fmt.Errorf("unexpected argument %q", fs.Arg(0))
	}
	if path != nil && *path == "" {
		p, err := config.DefaultPath()
		if err != nil {
			return err
		}
		*path = p
	}
	return nil
}

// thisMac is the real mac.
type thisMac struct{ dataDir string }

func (thisMac) Hostname() string {
	out, err := exec.Command("/usr/sbin/scutil", "--get", "LocalHostName").Output()
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(out))
}

func (thisMac) HasDeveloperTools() bool {
	return exec.Command("/usr/bin/xcode-select", "-p").Run() == nil
}

func (thisMac) InstallDeveloperTools() error {
	return exec.Command("/usr/bin/xcode-select", "--install").Run()
}

func (thisMac) AutoLoginUser() string {
	out, err := exec.Command("/usr/bin/defaults", "read", "/Library/Preferences/com.apple.loginwindow", "autoLoginUser").Output()
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(out))
}

func (thisMac) OpenLoginSettings() {
	_ = exec.Command("/usr/bin/open", "x-apple.systempreferences:com.apple.Users-Groups-Settings.extension").Run()
}
