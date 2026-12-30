// Package config holds the choices a user makes in `runintosh init`.
package config

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"

	"github.com/calinbogdan/runintosh/internal/host"
)

const (
	UseRunner     = "runner"
	UseSandcastle = "sandcastle"

	DeviceDedicated = "dedicated"
	DevicePersonal  = "personal"

	// StartBoot logs the user in automatically after a restart.
	StartBoot   = "boot"
	StartLogin  = "login"
	StartManual = "manual"

	RunDirect  = "direct"
	RunLinuxVM = "linux-vm"

	MinVMMemoryGB = 2
	version       = 1
)

type Config struct {
	Version   int      `json:"version"`
	Uses      []string `json:"uses"`
	Device    string   `json:"device"`
	Runner    *Runner  `json:"runner,omitempty"`
	RunIn     string   `json:"run_in"`
	VM        *VM      `json:"vm,omitempty"`
	KeepAwake bool     `json:"keep_awake"`
	// Metrics is nil while they are off.
	Metrics *Metrics `json:"metrics,omitempty"`
}

type Runner struct {
	// Repo is empty until setup picks it from the user's repositories.
	Repo  string `json:"repo,omitempty"`
	Start string `json:"start"`
	// Jobs is how many jobs may run at once. GitHub's runner takes one at a
	// time, so setup registers this many. Configs from before v0.2.2 lack it.
	Jobs int `json:"jobs,omitempty"`
}

// Count is how many runners to register.
func (r Runner) Count() int { return max(1, r.Jobs) }

// Metrics is where to send them. The headers, which hold the key, are kept in
// their own file: see HeadersPath.
type Metrics struct {
	Endpoint string `json:"endpoint"`
}

type VM struct {
	CPUs     int `json:"cpus"`
	MemoryGB int `json:"memory_gb"`
}

func (c Config) Has(use string) bool { return slices.Contains(c.Uses, use) }

// RunnerHere reports whether setup should install the runner directly on this Mac.
func (c Config) RunnerHere() bool {
	return c.Has(UseRunner) && c.Runner != nil && c.RunIn == RunDirect
}

// CanSetUp reports whether `runintosh setup` has anything to do.
func (c Config) CanSetUp() bool { return c.RunnerHere() || c.KeepAwake }

// NotYet names the choices that runintosh can save but not set up, or returns "".
func (c Config) NotYet() string {
	switch {
	case c.RunIn == RunLinuxVM:
		return "runintosh can't set up the Linux VM yet. To run jobs directly on this Mac instead, run: runintosh init"
	case c.Has(UseSandcastle):
		return "runintosh can't set up Sandcastle yet."
	}
	return ""
}

var repoPattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9-]*/[A-Za-z0-9._-]+$`)

func ValidateRepo(s string) error {
	if !repoPattern.MatchString(s) {
		return fmt.Errorf("repository must look like owner/name")
	}
	return nil
}

// ValidateJobs allows at most one job per core.
func ValidateJobs(n int, h host.Info) error {
	if n < 1 || n > h.CPUs {
		return fmt.Errorf("jobs at once must be between 1 and %d, the number of cores", h.CPUs)
	}
	return nil
}

func ValidateCPUs(n int, h host.Info) error {
	if n < 1 || n > h.CPUs {
		return fmt.Errorf("cores must be between 1 and %d", h.CPUs)
	}
	return nil
}

func ValidateMemory(gb int, h host.Info) error {
	if gb < MinVMMemoryGB || gb > h.MaxVMMemoryGB() {
		return fmt.Errorf("memory must be between %d and %d GB, which leaves 4 GB for macOS", MinVMMemoryGB, h.MaxVMMemoryGB())
	}
	return nil
}

// Validate checks that the choices are complete and possible on this Mac.
func (c Config) Validate(h host.Info) error {
	if len(c.Uses) == 0 {
		return errors.New("choose at least one use: runner or sandcastle")
	}
	for _, u := range c.Uses {
		if err := oneOf("use", u, UseRunner, UseSandcastle); err != nil {
			return err
		}
	}
	if err := oneOf("device", c.Device, DeviceDedicated, DevicePersonal); err != nil {
		return err
	}
	if c.Has(UseRunner) {
		if c.Runner == nil {
			return errors.New("the runner settings are missing")
		}
		if c.Runner.Repo != "" {
			if err := ValidateRepo(c.Runner.Repo); err != nil {
				return err
			}
		}
		if err := oneOf("start", c.Runner.Start, StartBoot, StartLogin, StartManual); err != nil {
			return err
		}
		if err := ValidateJobs(c.Runner.Jobs, h); err != nil {
			return err
		}
	}
	if err := oneOf("run-in", c.RunIn, RunDirect, RunLinuxVM); err != nil {
		return err
	}
	if c.Metrics != nil {
		if !c.RunnerHere() {
			return errors.New("metrics need a runner that runs directly on this Mac")
		}
		if err := ValidateEndpoint(c.Metrics.Endpoint); err != nil {
			return err
		}
	}
	if c.RunIn == RunLinuxVM {
		if why := h.VMUnsupported(); why != "" {
			return errors.New(why)
		}
		if c.VM == nil {
			return errors.New("the Linux VM needs a number of cores and an amount of memory")
		}
		if err := ValidateCPUs(c.VM.CPUs, h); err != nil {
			return err
		}
		return ValidateMemory(c.VM.MemoryGB, h)
	}
	return nil
}

func oneOf(field, got string, allowed ...string) error {
	if !slices.Contains(allowed, got) {
		return fmt.Errorf("%s must be one of %v, got %q", field, allowed, got)
	}
	return nil
}

// DefaultPath is ~/.config/runintosh/config.json, honouring XDG_CONFIG_HOME.
func DefaultPath() (string, error) {
	base := os.Getenv("XDG_CONFIG_HOME")
	if base == "" {
		home, err := os.UserHomeDir()
		if err != nil {
			return "", err
		}
		base = filepath.Join(home, ".config")
	}
	return filepath.Join(base, "runintosh", "config.json"), nil
}

// DataDir is ~/.local/share/runintosh, honouring XDG_DATA_HOME. Everything
// setup downloads or creates is recorded there, so reset can undo it.
func DataDir() (string, error) {
	base := os.Getenv("XDG_DATA_HOME")
	if base == "" {
		home, err := os.UserHomeDir()
		if err != nil {
			return "", err
		}
		base = filepath.Join(home, ".local", "share")
	}
	return filepath.Join(base, "runintosh"), nil
}

// Load reads a saved config. A missing file returns an error matching os.ErrNotExist.
func Load(path string) (Config, error) {
	var c Config
	data, err := os.ReadFile(path)
	if err != nil {
		return c, err
	}
	if err := json.Unmarshal(data, &c); err != nil {
		return c, fmt.Errorf("reading %s: %w", path, err)
	}
	if c.Version != version {
		return c, fmt.Errorf("%s has config version %d; this runintosh reads version %d", path, c.Version, version)
	}
	return c, nil
}

// Save replaces the config atomically.
func Save(path string, c Config) error {
	c.Version = version
	data, err := json.MarshalIndent(c, "", "  ")
	if err != nil {
		return err
	}
	return replace(path, append(data, '\n'))
}

// replace writes a file that only the user can read, all at once.
func replace(path string, data []byte) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, ".runintosh-*")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	if _, err := tmp.Write(data); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), path)
}
