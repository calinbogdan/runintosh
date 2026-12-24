// Package initcmd implements `runintosh init`: it asks what this Mac is for and
// saves the answers. It changes nothing else on the Mac.
package initcmd

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"net/http"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/charmbracelet/huh"
	"golang.org/x/term"

	"github.com/calinbogdan/runintosh/internal/config"
	"github.com/calinbogdan/runintosh/internal/host"
)

var (
	// ErrCancelled means the user backed out and nothing was saved.
	ErrCancelled = errors.New("cancelled; nothing was saved")
	// ErrNotReset means the user backed out of reset.
	ErrNotReset = errors.New("cancelled; your saved choices are unchanged")
	errNoUse    = errors.New("choose at least one")
)

type command struct {
	host     host.Info
	ask      prompter
	isPublic func(repo string) (bool, error)
	isTTY    func() bool
	out      io.Writer
}

// Run executes `runintosh init` with the arguments after "init".
func Run(args []string, out io.Writer) error {
	h, err := host.Detect()
	if err != nil {
		return err
	}
	c := command{host: h, ask: terminal{}, isPublic: repoIsPublic, isTTY: stdioIsTerminal, out: out}
	return c.run(args)
}

func stdioIsTerminal() bool {
	return term.IsTerminal(int(os.Stdin.Fd())) && term.IsTerminal(int(os.Stdout.Fd()))
}

func (c command) run(args []string) error {
	fs := flag.NewFlagSet("runintosh init", flag.ContinueOnError)
	fs.SetOutput(c.out)
	fs.Usage = func() {
		fmt.Fprintln(c.out, "Choose what this Mac is for. Saves your answers and changes nothing else.\n\nUsage: runintosh init [flags]\n\nFlags preset the answers; add --yes to skip the questions.")
		fs.PrintDefaults()
	}
	path := fs.String("config", "", "config `file` (default ~/.config/runintosh/config.json)")
	uses := fs.String("use", "", "comma-separated: runner, sandcastle")
	device := fs.String("device", "", "dedicated or personal")
	repo := fs.String("repo", "", "GitHub repository for the runner, as `owner/name`")
	start := fs.String("start", "", "when the runner starts: boot (automatic login), login or manual")
	runIn := fs.String("run-in", "", "where jobs run: direct or linux-vm")
	cpus := fs.Int("cpus", 0, "cores for the Linux VM")
	memory := fs.Int("memory", 0, "`GB` of memory for the Linux VM")
	awake := fs.Bool("keep-awake", false, "stop this Mac from sleeping")
	allowPublic := fs.Bool("allow-public-repo", false, "allow a public repository, whose pull requests may run code on this Mac")
	yes := fs.Bool("yes", false, "save without asking questions")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if fs.NArg() > 0 {
		return fmt.Errorf("unexpected argument %q", fs.Arg(0))
	}
	if !*yes && !c.isTTY() {
		return errors.New("init needs a terminal; pass the answers as flags with --yes instead")
	}
	if *path == "" {
		p, err := config.DefaultPath()
		if err != nil {
			return err
		}
		*path = p
	}

	cfg, err := config.Load(*path)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	if cfg.Runner == nil {
		cfg.Runner = &config.Runner{}
	}
	if cfg.VM == nil {
		cfg.VM = &config.VM{}
	}
	awakeSet := err == nil // a saved answer counts as set
	fs.Visit(func(f *flag.Flag) {
		switch f.Name {
		case "use":
			cfg.Uses = splitList(*uses)
		case "device":
			if cfg.Device != "" && cfg.Device != *device {
				resetDeviceAnswers(&cfg)
				awakeSet = false
			}
			cfg.Device = *device
		}
	})
	fs.Visit(func(f *flag.Flag) {
		switch f.Name {
		case "repo":
			cfg.Runner.Repo = *repo
		case "start":
			cfg.Runner.Start = *start
		case "run-in":
			cfg.RunIn = *runIn
		case "cpus":
			cfg.VM.CPUs = *cpus
		case "memory":
			cfg.VM.MemoryGB = *memory
		case "keep-awake":
			cfg.KeepAwake, awakeSet = *awake, true
		}
	})
	if *yes && cfg.RunIn != config.RunLinuxVM && (flagSet(fs, "cpus") || flagSet(fs, "memory")) {
		return errors.New("--cpus and --memory need --run-in linux-vm; macOS can't limit jobs that run directly on it")
	}

	if *yes {
		// Leave sleep alone unless told otherwise: --yes means nobody saw the question.
		c.fillDefaults(&cfg)
	} else if err := c.askAll(&cfg, awakeSet, *allowPublic); err != nil {
		if errors.Is(err, huh.ErrUserAborted) {
			return ErrCancelled
		}
		return err
	}

	if !cfg.Has(config.UseRunner) {
		cfg.Runner = nil
	}
	if cfg.RunIn != config.RunLinuxVM {
		cfg.VM = nil
	}
	if err := cfg.Validate(c.host); err != nil {
		return err
	}
	if *yes && cfg.Runner != nil {
		if err := c.checkRepo(cfg.Runner.Repo, *allowPublic); err != nil {
			return err
		}
	}

	c.summary(cfg)
	if !*yes {
		ok, err := c.ask.confirm("Save these choices?", "", true)
		if errors.Is(err, huh.ErrUserAborted) || (err == nil && !ok) {
			return ErrCancelled
		}
		if err != nil {
			return err
		}
	}
	if err := config.Save(*path, cfg); err != nil {
		return err
	}
	fmt.Fprintf(c.out, "Saved to %s\nNothing on this Mac has been set up or changed yet.\n", *path)
	return nil
}

func (c command) askAll(cfg *config.Config, awakeSet, allowPublic bool) error {
	var err error
	if cfg.Uses, err = c.ask.multi("What do you want to use this Mac for?", []option{
		{"GitHub Actions self-hosted runner", config.UseRunner},
		{"Sandcastle: coding agents in sandboxes", config.UseSandcastle},
	}, cfg.Uses); err != nil {
		return err
	}

	previous := cfg.Device
	if cfg.Device, err = c.ask.choose("What kind of Mac is this?", "", []option{
		{"Dedicated: bought or set aside for this", config.DeviceDedicated},
		{"Personal: I also use it day to day", config.DevicePersonal},
	}, cfg.Device); err != nil {
		return err
	}
	if previous != "" && previous != cfg.Device {
		resetDeviceAnswers(cfg)
		awakeSet = false
	}
	c.fillDefaults(cfg)

	if cfg.Has(config.UseRunner) {
		if cfg.Runner.Repo, err = c.ask.text("Which GitHub repository should it run jobs for?", "owner/name", cfg.Runner.Repo, func(s string) error {
			if err := config.ValidateRepo(s); err != nil {
				return err
			}
			// Only refuse here: printing a warning would garble the open prompt.
			if public, err := c.isPublic(s); err == nil && public && !allowPublic {
				return publicRepoError(s)
			}
			return nil
		}); err != nil {
			return err
		}
		if err := c.checkRepo(cfg.Runner.Repo, allowPublic); err != nil {
			return err
		}
		if cfg.Runner.Start, err = c.ask.choose("When should the runner start?", c.startHelp(), []option{
			{"After every restart, by logging in to this Mac automatically", config.StartBoot},
			{"When I log in", config.StartLogin},
			{"Only when I start it", config.StartManual},
		}, cfg.Runner.Start); err != nil {
			return err
		}
	}

	if why := c.host.VMUnsupported(); why != "" {
		fmt.Fprintf(c.out, "Jobs will run directly on this Mac, without core or memory limits: %s.\n", why)
		cfg.RunIn = config.RunDirect
	} else if cfg.RunIn, err = c.ask.choose("Where should jobs and agents run?", "macOS can only limit cores and memory inside a VM.", []option{
		{"Directly on this Mac: can use Xcode, no core or memory limits", config.RunDirect},
		{"In a Linux VM: you set the cores and memory, no Xcode", config.RunLinuxVM},
	}, cfg.RunIn); err != nil {
		return err
	}
	if cfg.RunIn == config.RunLinuxVM {
		if cfg.VM.CPUs, err = c.number("How many cores can it use?", fmt.Sprintf("This Mac has %d.", c.host.CPUs), cfg.VM.CPUs, config.ValidateCPUs); err != nil {
			return err
		}
		if cfg.VM.MemoryGB, err = c.number("How many GB of memory can it use?", fmt.Sprintf("This Mac has %d GB. Up to %d GB is available.", c.host.MemoryGB, c.host.MaxVMMemoryGB()), cfg.VM.MemoryGB, config.ValidateMemory); err != nil {
			return err
		}
	}

	if cfg.Device == config.DeviceDedicated {
		if !awakeSet {
			cfg.KeepAwake = true
		}
		cfg.KeepAwake, err = c.ask.confirm("Stop this Mac from sleeping?", "While it sleeps, no jobs or agents run.", cfg.KeepAwake)
	}
	return err
}

func (c command) startHelp() string {
	help := "Automatic login needs FileVault off, so anyone with the Mac could read its data."
	if c.host.FileVaultOn {
		help += " FileVault is on now."
	}
	return help
}

func (c command) number(title, help string, current int, validate func(int, host.Info) error) (int, error) {
	s, err := c.ask.text(title, help, strconv.Itoa(current), func(s string) error {
		n, err := strconv.Atoi(strings.TrimSpace(s))
		if err != nil {
			return errors.New("enter a whole number")
		}
		return validate(n, c.host)
	})
	if err != nil {
		return 0, err
	}
	return strconv.Atoi(strings.TrimSpace(s))
}

// resetDeviceAnswers drops answers whose sensible default depends on the kind of Mac.
func resetDeviceAnswers(cfg *config.Config) {
	cfg.Runner.Start = ""
	cfg.VM = &config.VM{}
	cfg.KeepAwake = false
}

// fillDefaults fills unanswered questions. Defaults never turn on automatic
// login, which weakens the Mac's security: the user has to pick it.
func (c command) fillDefaults(cfg *config.Config) {
	if cfg.Runner.Start == "" {
		cfg.Runner.Start = config.StartManual
		if cfg.Device == config.DeviceDedicated {
			cfg.Runner.Start = config.StartLogin
		}
	}
	if cfg.RunIn == "" {
		cfg.RunIn = config.RunDirect
	}
	cpus, memory := c.host.CPUs/2, c.host.MemoryGB/2
	if cfg.Device == config.DeviceDedicated {
		cpus, memory = c.host.CPUs-2, c.host.MaxVMMemoryGB()
	}
	if cfg.VM.CPUs == 0 {
		cfg.VM.CPUs = max(1, cpus)
	}
	if cfg.VM.MemoryGB == 0 {
		cfg.VM.MemoryGB = min(memory, c.host.MaxVMMemoryGB())
	}
}

// checkRepo refuses public repositories. If GitHub can't be reached it warns
// and carries on, so init works offline.
func (c command) checkRepo(repo string, allowPublic bool) error {
	if allowPublic {
		return nil
	}
	public, err := c.isPublic(repo)
	if err != nil {
		fmt.Fprintf(c.out, "Warning: couldn't check whether %s is public (%v). Only use a private repository.\n", repo, err)
		return nil
	}
	if public {
		return publicRepoError(repo)
	}
	return nil
}

func publicRepoError(repo string) error {
	return fmt.Errorf("%s is public, so a stranger's pull request could run code on this Mac. Use a private repository, or pass --allow-public-repo", repo)
}

// repoIsPublic asks GitHub without credentials, so only public repositories are
// visible. A private and a missing repository look the same.
func repoIsPublic(repo string) (bool, error) {
	client := http.Client{Timeout: 5 * time.Second}
	resp, err := client.Get("https://api.github.com/repos/" + repo)
	if err != nil {
		return false, err
	}
	defer resp.Body.Close()
	switch resp.StatusCode {
	case http.StatusOK:
		return true, nil
	case http.StatusNotFound:
		return false, nil
	}
	return false, fmt.Errorf("GitHub answered %s", resp.Status)
}

func (c command) summary(cfg config.Config) {
	line := func(k, v string) { fmt.Fprintf(c.out, "  %-12s %s\n", k, v) }
	fmt.Fprintln(c.out, "\nYour choices")
	line("Use", strings.Join(cfg.Uses, ", "))
	line("Mac", cfg.Device)
	if cfg.Runner != nil {
		line("Repository", cfg.Runner.Repo)
		line("Starts", map[string]string{
			config.StartBoot:   "after every restart, with automatic login",
			config.StartLogin:  "when you log in",
			config.StartManual: "only when you start it",
		}[cfg.Runner.Start])
	}
	if cfg.VM != nil {
		line("Runs in", fmt.Sprintf("Linux VM with %d cores and %d GB of memory", cfg.VM.CPUs, cfg.VM.MemoryGB))
	} else {
		line("Runs in", "macOS directly, without core or memory limits")
	}
	if cfg.KeepAwake {
		line("Sleep", "off")
	} else {
		line("Sleep", "unchanged")
	}
	if cfg.Runner != nil && cfg.Runner.Start == config.StartBoot && c.host.FileVaultOn {
		fmt.Fprintln(c.out, "\n  FileVault is on. Turn it off in System Settings before automatic login can work.")
	}
	fmt.Fprintln(c.out)
}

func flagSet(fs *flag.FlagSet, name string) bool {
	found := false
	fs.Visit(func(f *flag.Flag) { found = found || f.Name == name })
	return found
}

func splitList(s string) []string {
	var out []string
	for _, p := range strings.Split(s, ",") {
		if p = strings.TrimSpace(p); p != "" {
			out = append(out, p)
		}
	}
	return out
}
