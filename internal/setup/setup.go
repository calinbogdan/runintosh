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
		ask: prompt.Terminal{}, isTTY: prompt.IsTTY, out: out, onlineWait: 45 * time.Second,
	}, nil
}

// Run executes `runintosh setup` with the arguments after "setup".
func Run(ctx context.Context, args []string, out io.Writer) error {
	c, err := newCommand(ctx, out)
	if err != nil {
		return err
	}
	return c.setup(args)
}

func (c command) runnerDir() string { return filepath.Join(c.dataDir, "runner") }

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
	if !cfg.CanSetUp() && !c.mac.KeepsAwake() {
		return errors.New("nothing to set up")
	}

	current, err := runner.Load(c.runnerDir())
	if err != nil {
		return err
	}
	if current != nil && (!cfg.RunnerHere() || cfg.Runner.Repo != "" && !strings.EqualFold(current.Repo, cfg.Runner.Repo)) {
		return fmt.Errorf("this Mac already runs jobs for %s. Remove that runner with: runintosh reset", current.Repo)
	}
	if current != nil && cfg.Runner.Repo == "" {
		cfg.Runner.Repo = current.Repo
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
		if current, err = c.setUpRunner(&cfg, *path, current, *allowPublic, *yes); err != nil {
			return err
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
	if current == nil {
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

func (c command) plan(cfg config.Config, current *runner.Runner) {
	c.printf("\nrunintosh will:")
	if cfg.RunnerHere() {
		repo := cfg.Runner.Repo
		if repo == "" {
			repo = "a private repository you pick"
		}
		if current == nil {
			c.printf("  • log in to GitHub in your browser, unless you already are")
			c.printf("  • download GitHub's runner and register it for %s", repo)
		} else {
			c.printf("  • keep the runner already registered for %s", repo)
		}
		if cfg.Runner.Start == config.StartManual {
			c.printf("  • leave starting it to you")
		} else {
			c.printf("  • start it now and whenever you log in to this Mac")
		}
	}
	if cfg.KeepAwake {
		c.printf("  • keep this Mac awake while it is plugged in and you are logged in")
	}
	if cfg.RunnerHere() {
		c.printf("\nJobs run as you, so they can read your files. Only use a repository whose contributors you trust.")
	}
	c.printf("To undo all of it, run: runintosh reset\n")
}

func (c command) setUpRunner(cfg *config.Config, path string, r *runner.Runner, allowPublic, yes bool) (*runner.Runner, error) {
	// First, because gh looks for Git, and without the tools that opens Apple's installer.
	if err := c.developerTools(yes); err != nil {
		return nil, err
	}
	if err := c.logIn(yes); err != nil {
		return nil, err
	}
	if r == nil {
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
	}
	if err := c.checkRepo(cfg.Runner.Repo, allowPublic); err != nil {
		return nil, err
	}
	if r != nil {
		// Someone may have removed it on GitHub, where it would never get a job.
		if _, err := c.onGitHub(r); err != nil {
			return nil, err
		}
	} else {
		var err error
		if r, err = c.register(cfg.Runner.Repo); err != nil {
			return nil, err
		}
		c.printf("✓ Registered the runner %s for %s", r.Name, r.Repo)
	}

	if cfg.Runner.Start == config.StartManual {
		if err := r.RemoveService(c.ctx); err != nil {
			return nil, err
		}
		return r, nil
	}
	if r.Running() && !r.HasService() {
		return nil, errors.New("the runner is running in another window; stop it there with Ctrl+C, then run setup again")
	}
	if err := r.AddService(c.ctx); err != nil {
		return nil, err
	}
	c.printf("Waiting for the runner to connect to GitHub...")
	if err := c.waitOnline(r); err != nil {
		return nil, err
	}
	c.printf("✓ The runner is online and ready for jobs")
	return r, nil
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

func (c command) register(repo string) (*runner.Runner, error) {
	type download struct {
		OS           string
		Architecture string
		URL          string `json:"download_url"`
		SHA256       string `json:"sha256_checksum"`
	}
	var downloads []download
	if err := c.gh.API("GET", "repos/"+repo+"/actions/runners/downloads", nil, &downloads); err != nil {
		return nil, err
	}
	arch := map[string]string{"arm64": "arm64", "amd64": "x64"}[runtime.GOARCH]
	i := slices.IndexFunc(downloads, func(d download) bool {
		return d.OS == "osx" && d.Architecture == arch && d.SHA256 != ""
	})
	if i < 0 {
		return nil, errors.New("GitHub has no runner download for this Mac")
	}
	c.printf("Downloading GitHub's runner...")
	if err := runner.Install(c.ctx, downloads[i].URL, downloads[i].SHA256, c.runnerDir()); err != nil {
		return nil, err
	}

	existing, err := github.Runners(c.gh, repo)
	if err != nil {
		return nil, err
	}
	taken := func(name string) bool {
		return slices.ContainsFunc(existing, func(r github.Runner) bool { return strings.EqualFold(r.Name, name) })
	}
	base := strings.Trim(notNameSafe.ReplaceAllString(c.mac.Hostname(), "-"), "-")
	if base == "" {
		base = "mac"
	}
	base = base[:min(len(base), 50)]
	name := base
	for n := 2; taken(name); n++ {
		name = fmt.Sprintf("%s-%d", base, n)
	}

	// Tokens last an hour, so ask only now.
	var token struct{ Token string }
	if err := c.gh.API("POST", "repos/"+repo+"/actions/runners/registration-token", nil, &token); err != nil {
		return nil, err
	}
	return runner.Register(c.ctx, c.runnerDir(), repo, token.Token, name)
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

// Start executes `runintosh start`, which becomes the runner until Ctrl+C.
func Start(ctx context.Context, args []string, out io.Writer, execve func(string, []string, []string) error) error {
	c, err := newCommand(ctx, out)
	if err != nil {
		return err
	}
	if len(args) > 0 {
		if slices.Contains([]string{"-h", "-help", "--help"}, args[0]) {
			c.printf("Run the runner in this window until you press Ctrl+C.\n\nUsage: runintosh start")
			return nil
		}
		return fmt.Errorf("unexpected argument %q", args[0])
	}
	r, err := runner.Load(c.runnerDir())
	if err != nil {
		return err
	}
	if r == nil {
		return errors.New("this Mac has no runner yet; run: runintosh setup")
	}
	if r.Running() {
		c.printf("The runner is already running.")
		return nil
	}
	if r.HasService() {
		if err := r.AddService(c.ctx); err != nil {
			return err
		}
		c.printf("Started the runner in the background.")
		return nil
	}
	c.printf("Running jobs for %s. Press Ctrl+C to stop.", r.Repo)
	return execve(r.Command())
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
