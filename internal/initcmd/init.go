// Package initcmd implements `runintosh init`: it asks what this Mac is for and
// saves the answers. It changes nothing else on the Mac: package setup does that.
package initcmd

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/calinbogdan/runintosh/internal/config"
	"github.com/calinbogdan/runintosh/internal/host"
	"github.com/calinbogdan/runintosh/internal/prompt"
)

// headersVar is OTel's own variable. init reads the key from it, not from a
// flag, because every process can read command lines.
const headersVar = "OTEL_EXPORTER_OTLP_METRICS_HEADERS"

// ErrCancelled means the user backed out and nothing was saved.
var ErrCancelled = errors.New("cancelled; nothing was saved")

type command struct {
	host     host.Info
	ask      prompt.Prompter
	isPublic func(repo string) (bool, error)
	isTTY    func() bool
	out      io.Writer
	// setUp offers to act on the saved choices.
	setUp func(path string, allowPublic bool) error
}

// Run executes `runintosh init` with the arguments after "init". Once the
// answers are saved, it calls setUp if there is something to set up.
func Run(args []string, out io.Writer, setUp func(path string, allowPublic bool) error) error {
	h, err := host.Detect()
	if err != nil {
		return err
	}
	c := command{host: h, ask: prompt.Terminal{}, isPublic: repoIsPublic, isTTY: prompt.IsTTY, out: out, setUp: setUp}
	return c.run(args)
}

func (c command) run(args []string) error {
	fs := flag.NewFlagSet("runintosh init", flag.ContinueOnError)
	fs.SetOutput(c.out)
	fs.Usage = func() {
		fmt.Fprintln(c.out, "Choose what this Mac is for. Saves your answers, then offers to set it up.\n\nUsage: runintosh init [flags]\n\nFlags preset the answers; add --yes to skip the questions.")
		fs.PrintDefaults()
	}
	path := fs.String("config", "", "config `file` (default ~/.config/runintosh/config.json)")
	uses := fs.String("use", "", "comma-separated: runner, sandcastle")
	device := fs.String("device", "", "dedicated or personal")
	repo := fs.String("repo", "", "GitHub repository for the runner, as `owner/name`")
	start := fs.String("start", "", "when the runner starts: boot (automatic login), login or manual")
	jobs := fs.Int("jobs", 1, "how many jobs the runner may run at once")
	runIn := fs.String("run-in", "", "where jobs run: direct or linux-vm")
	cpus := fs.Int("cpus", 0, "cores for the Linux VM")
	memory := fs.Int("memory", 0, "`GB` of memory for the Linux VM")
	awake := fs.Bool("keep-awake", false, "stop this Mac from sleeping")
	endpoint := fs.String("metrics-endpoint", "", "full `URL` to send metrics to, or \"\" to turn them off; with --yes, headers come from "+headersVar)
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
	headers, err := config.LoadHeaders(*path)
	if err != nil {
		return err
	}
	// The saved headers hold a key for this service, and no other.
	savedFor := serviceOf(cfg.Metrics)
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
		case "jobs":
			cfg.Runner.Jobs = *jobs
		case "run-in":
			cfg.RunIn = *runIn
		case "cpus":
			cfg.VM.CPUs = *cpus
		case "memory":
			cfg.VM.MemoryGB = *memory
		case "keep-awake":
			cfg.KeepAwake, awakeSet = *awake, true
		case "metrics-endpoint":
			cfg.Metrics = nil
			if *endpoint != "" {
				cfg.Metrics = &config.Metrics{Endpoint: *endpoint}
			}
		}
	})
	// Checked here because 0 would otherwise count as unanswered.
	if flagSet(fs, "jobs") {
		if err := config.ValidateJobs(*jobs, c.host); err != nil {
			return err
		}
	}
	if *yes && cfg.RunIn != config.RunLinuxVM && (flagSet(fs, "cpus") || flagSet(fs, "memory")) {
		return errors.New("--cpus and --memory need --run-in linux-vm; macOS can't limit jobs that run directly on it")
	}

	if *yes {
		// Leave sleep alone unless told otherwise: --yes means nobody saw the question.
		c.fillDefaults(&cfg)
		if value, ok := os.LookupEnv(headersVar); ok {
			headers = strings.TrimSpace(value)
		} else {
			c.dropForeignKey(&headers, savedFor, cfg.Metrics, "Set "+headersVar+" to send new ones.")
		}
	} else if err := c.askAll(&cfg, &headers, savedFor, awakeSet, *allowPublic); err != nil {
		if errors.Is(err, prompt.ErrAborted) {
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
	if !cfg.RunnerHere() {
		if flagSet(fs, "metrics-endpoint") && *endpoint != "" {
			return config.ErrMetricsNeedRunner
		}
		cfg.Metrics = nil
	}
	if cfg.Metrics != nil {
		if _, err := config.ParseHeaders(headers); err != nil {
			return err
		}
	}
	if err := cfg.Validate(c.host); err != nil {
		return err
	}
	if *yes && cfg.Runner != nil {
		if cfg.Runner.Repo == "" {
			return errors.New("--yes needs --repo for the runner")
		}
		if err := c.checkRepo(cfg.Runner.Repo, *allowPublic); err != nil {
			return err
		}
	}

	c.summary(cfg)
	if !*yes {
		ok, err := c.ask.Confirm("Save these choices?", "", true)
		if errors.Is(err, prompt.ErrAborted) || (err == nil && !ok) {
			return ErrCancelled
		}
		if err != nil {
			return err
		}
	}
	if err := saveChoices(*path, cfg, headers); err != nil {
		return err
	}
	fmt.Fprintf(c.out, "Saved to %s\n", *path)
	if why := cfg.NotYet(); why != "" {
		fmt.Fprintln(c.out, why)
	}
	if !cfg.CanSetUp() {
		fmt.Fprintln(c.out, "Nothing on this Mac has been set up or changed yet.")
		return nil
	}
	if *yes {
		fmt.Fprintln(c.out, "Nothing on this Mac has been changed. To set it up, run: runintosh setup")
		return nil
	}
	return c.setUp(*path, *allowPublic)
}

// saveChoices saves the config and its headers, which are removed if metrics are off.
func saveChoices(path string, cfg config.Config, headers string) error {
	if cfg.Metrics == nil {
		headers = ""
	}
	// Before the config, which is what turns metrics on.
	if err := config.SaveHeaders(path, headers); err != nil {
		return err
	}
	return config.Save(path, cfg)
}

// serviceOf is the service that metrics go to, or "" while they are off.
func serviceOf(m *config.Metrics) string {
	if m == nil {
		return ""
	}
	u, err := url.Parse(m.Endpoint)
	if err != nil {
		return ""
	}
	return u.Host
}

// dropForeignKey removes headers saved for a service other than m's, and says so.
func (c command) dropForeignKey(headers *string, savedFor string, m *config.Metrics, next string) {
	if *headers != "" && savedFor != "" && m != nil && serviceOf(m) != savedFor {
		fmt.Fprintln(c.out, "The saved headers were for another service, so they are removed. "+next)
		*headers = ""
	}
}

func (c command) askAll(cfg *config.Config, headers *string, savedFor string, awakeSet, allowPublic bool) error {
	var err error
	if cfg.Uses, err = c.ask.Multi("What do you want to use this Mac for?", []prompt.Option{
		{Label: "GitHub Actions self-hosted runner", Value: config.UseRunner},
		{Label: "Sandcastle: coding agents in sandboxes", Value: config.UseSandcastle},
	}, cfg.Uses); err != nil {
		return err
	}

	previous := cfg.Device
	if cfg.Device, err = c.ask.Choose("What kind of Mac is this?", "", []prompt.Option{
		{Label: "Dedicated: bought or set aside for this", Value: config.DeviceDedicated},
		{Label: "Personal: I also use it day to day", Value: config.DevicePersonal},
	}, cfg.Device); err != nil {
		return err
	}
	if previous != "" && previous != cfg.Device {
		resetDeviceAnswers(cfg)
		awakeSet = false
	}
	c.fillDefaults(cfg)

	if cfg.Has(config.UseRunner) {
		if cfg.Runner.Repo, err = c.ask.Text("Which GitHub repository should it run jobs for?", "owner/name, or leave empty to pick from a list after logging in to GitHub", cfg.Runner.Repo, func(s string) error {
			if s == "" {
				return nil
			}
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
		if cfg.Runner.Repo != "" {
			if err := c.checkRepo(cfg.Runner.Repo, allowPublic); err != nil {
				return err
			}
		}
		if cfg.Runner.Start, err = c.ask.Choose("When should the runner start?", c.startHelp(), []prompt.Option{
			{Label: "After every restart, by logging in to this Mac automatically", Value: config.StartBoot},
			{Label: "When I log in", Value: config.StartLogin},
			{Label: "Only when I start it", Value: config.StartManual},
		}, cfg.Runner.Start); err != nil {
			return err
		}
	}

	if why := c.host.VMUnsupported(); why != "" {
		fmt.Fprintf(c.out, "Jobs will run directly on this Mac, without core or memory limits: %s.\n", why)
		cfg.RunIn = config.RunDirect
	} else if cfg.RunIn, err = c.ask.Choose("Where should jobs and agents run?", "macOS can only limit cores and memory inside a VM.", []prompt.Option{
		{Label: "Directly on this Mac: can use Xcode, no core or memory limits", Value: config.RunDirect},
		{Label: "In a Linux VM: you set the cores and memory, no Xcode", Value: config.RunLinuxVM},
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

	if cfg.RunnerHere() {
		if cfg.Runner.Jobs, err = c.number("How many jobs can run at once?", "They share this Mac's cores, memory and your user account. Start with 1 or 2.", cfg.Runner.Jobs, config.ValidateJobs); err != nil {
			return err
		}
	}

	if cfg.Device == config.DeviceDedicated {
		if !awakeSet {
			cfg.KeepAwake = true
		}
		if cfg.KeepAwake, err = c.ask.Confirm("Stop this Mac from sleeping?", "While it sleeps, no jobs or agents run. Applies while it is plugged in and you are logged in.", cfg.KeepAwake); err != nil {
			return err
		}
	}

	if cfg.RunnerHere() {
		return c.askMetrics(cfg, headers, savedFor, cfg.Metrics != nil)
	}
	return nil
}

func (c command) askMetrics(cfg *config.Config, headers *string, savedFor string, on bool) error {
	on, err := c.ask.Confirm("Send metrics about this Mac?", "To a service you choose, such as PostHog, Datadog, Dash0 or your own OpenTelemetry collector.", on)
	if err != nil {
		return err
	}
	if !on {
		cfg.Metrics = nil
		return nil
	}
	current := ""
	if cfg.Metrics != nil {
		current = cfg.Metrics.Endpoint
	}
	endpoint, err := c.ask.Text("What is the metrics URL?", "The full OTLP/HTTP URL your service gives you for metrics. It is used exactly as given.", current, config.ValidateEndpoint)
	if err != nil {
		return err
	}
	cfg.Metrics = &config.Metrics{Endpoint: endpoint}
	c.dropForeignKey(headers, savedFor, cfg.Metrics, "Enter new ones if this service needs them.")
	*headers, err = c.ask.Secret("Which headers does your service need?",
		"name=value,name=value, such as Authorization=Bearer <token>. Leave empty for none. Jobs can read them, so use a key that can only send data.",
		*headers, func(s string) error { _, err := config.ParseHeaders(s); return err })
	*headers = strings.TrimSpace(*headers)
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
	s, err := c.ask.Text(title, help, strconv.Itoa(current), func(s string) error {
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
	if cfg.Runner.Jobs == 0 {
		cfg.Runner.Jobs = 1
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
		repo := cfg.Runner.Repo
		if repo == "" {
			repo = "pick after logging in to GitHub"
		}
		line("Repository", repo)
		line("Starts", map[string]string{
			config.StartBoot:   "after every restart, with automatic login",
			config.StartLogin:  "when you log in",
			config.StartManual: "only when you start it",
		}[cfg.Runner.Start])
		line("Jobs at once", strconv.Itoa(cfg.Runner.Jobs))
	}
	if cfg.VM != nil {
		line("Runs in", fmt.Sprintf("Linux VM with %d cores and %d GB of memory", cfg.VM.CPUs, cfg.VM.MemoryGB))
	} else {
		line("Runs in", "macOS directly, without core or memory limits")
	}
	if cfg.KeepAwake {
		line("Sleep", "off while plugged in and logged in")
	} else {
		line("Sleep", "unchanged")
	}
	if cfg.Metrics == nil {
		line("Metrics", "off")
	} else {
		line("Metrics", config.Redacted(cfg.Metrics.Endpoint))
		c.metricsNotice(cfg.Metrics.Endpoint)
	}
	if cfg.Runner != nil && cfg.Runner.Start == config.StartBoot && c.host.FileVaultOn {
		fmt.Fprintln(c.out, "\n  FileVault is on. Turn it off in System Settings before automatic login can work.")
	}
	fmt.Fprintln(c.out)
}

// metricsNotice says what is sent, and who can read the key.
func (c command) metricsNotice(endpoint string) {
	fmt.Fprintln(c.out, "\n  Metrics carry this Mac's name and a random ID, the names of its runners, repository,\n  workflows and jobs, and job results. Never branch or step names.")
	fmt.Fprintln(c.out, "  Jobs run as you, so they can read the key. Use one that can only send data.")
	if config.Unencrypted(endpoint) {
		fmt.Fprintln(c.out, "  Warning: http to another machine isn't encrypted, so the key and readings can be read on the way.")
	}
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
