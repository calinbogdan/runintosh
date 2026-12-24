// Package runner installs GitHub's self-hosted runner on this Mac and removes it.
// It keeps no records of its own: the runner's files say what is installed.
package runner

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
)

// Runner is a registered runner in Dir.
type Runner struct {
	Dir  string
	Repo string
	Name string
	ID   int64
}

// Load reads the runner registered in dir. It returns nil if there is none.
func Load(dir string) (*Runner, error) {
	data, err := os.ReadFile(filepath.Join(dir, ".runner"))
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var s struct {
		AgentID   int64
		AgentName string
		GitHubURL string
	}
	// The runner writes this file with a byte order mark.
	if err := json.Unmarshal(bytes.TrimPrefix(data, []byte("\xef\xbb\xbf")), &s); err != nil {
		return nil, fmt.Errorf("reading the runner's settings in %s: %w", dir, err)
	}
	repo, ok := strings.CutPrefix(s.GitHubURL, "https://github.com/")
	if !ok || s.AgentName == "" {
		return nil, fmt.Errorf("the runner's settings in %s are incomplete", dir)
	}
	return &Runner{Dir: dir, Repo: strings.TrimSuffix(repo, "/"), Name: s.AgentName, ID: s.AgentID}, nil
}

// Dir is where a Mac's n-th runner lives, counting from 1.
func Dir(dataDir string, n int) string {
	if n == 1 {
		return filepath.Join(dataDir, "runner")
	}
	return filepath.Join(dataDir, "runner-"+strconv.Itoa(n))
}

// Dirs lists the numbers of the runner folders in dataDir, registered or not.
func Dirs(dataDir string) ([]int, error) {
	entries, err := os.ReadDir(dataDir)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return nil, err
	}
	var out []int
	for _, e := range entries {
		n := 1
		if rest, ok := strings.CutPrefix(e.Name(), "runner-"); ok {
			n, _ = strconv.Atoi(rest)
		}
		if e.IsDir() && n > 0 && filepath.Join(dataDir, e.Name()) == Dir(dataDir, n) {
			out = append(out, n)
		}
	}
	slices.Sort(out)
	return out, nil
}

// LoadAll reads every registered runner, in order.
func LoadAll(dataDir string) ([]*Runner, error) {
	dirs, err := Dirs(dataDir)
	if err != nil {
		return nil, err
	}
	var out []*Runner
	for _, n := range dirs {
		r, err := Load(Dir(dataDir, n))
		if err != nil {
			return nil, err
		}
		if r != nil {
			out = append(out, r)
		}
	}
	return out, nil
}

// Install unpacks the runner into dir, replacing an unfinished install.
func Install(ctx context.Context, archive, dir string) error {
	if r, err := Load(dir); err != nil || r != nil {
		return fmt.Errorf("%s already holds a registered runner", dir)
	}
	if err := os.RemoveAll(dir); err != nil {
		return err
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	if out, err := exec.CommandContext(ctx, "/usr/bin/tar", "-xzf", archive, "-C", dir).CombinedOutput(); err != nil {
		return fmt.Errorf("unpacking the runner: %w: %s", err, out)
	}
	return nil
}

// Register connects the runner in dir to a repository.
func Register(ctx context.Context, dir, repo, token, name string) (*Runner, error) {
	cmd := script(ctx, dir, "config.sh", "--unattended", "--url", "https://github.com/"+repo, "--name", name)
	// Not an argument: every process on the Mac can read those.
	cmd.Env = append(os.Environ(), "ACTIONS_RUNNER_INPUT_TOKEN="+token)
	if err := run(cmd); err != nil {
		return nil, fmt.Errorf("registering the runner: %w", err)
	}
	r, err := Load(dir)
	if err == nil && r == nil {
		err = errors.New("the runner didn't save its registration")
	}
	return r, err
}

// service returns the path of the runner's LaunchAgent, or "" if it has none.
func (r *Runner) service() (string, error) {
	data, err := os.ReadFile(filepath.Join(r.Dir, ".service"))
	if errors.Is(err, os.ErrNotExist) {
		return "", nil
	}
	return strings.TrimSpace(string(data)), err
}

// HasService reports whether the runner starts at login.
func (r *Runner) HasService() bool {
	path, err := r.service()
	return err != nil || path != ""
}

// AddService makes the runner start now and at every login.
func (r *Runner) AddService(ctx context.Context) error {
	if !r.HasService() {
		if err := run(script(ctx, r.Dir, "svc.sh", "install")); err != nil {
			return fmt.Errorf("adding the runner's login item: %w", err)
		}
	}
	if r.Running() {
		return nil
	}
	if err := run(script(ctx, r.Dir, "svc.sh", "start")); err != nil {
		return fmt.Errorf("starting the runner: %w", err)
	}
	return nil
}

// RemoveService stops the runner and removes its login item and logs.
func (r *Runner) RemoveService(ctx context.Context) error {
	plist, err := r.service()
	if err != nil || plist == "" {
		return err
	}
	if _, err := os.Stat(plist); errors.Is(err, os.ErrNotExist) {
		// Someone already deleted the login item; svc.sh would fail on that.
		if err := os.Remove(filepath.Join(r.Dir, ".service")); err != nil {
			return err
		}
	} else if err := run(script(ctx, r.Dir, "svc.sh", "uninstall")); err != nil {
		return fmt.Errorf("removing the runner's login item: %w", err)
	}
	label := strings.TrimSuffix(filepath.Base(plist), ".plist")
	if home, err := os.UserHomeDir(); err == nil && strings.HasPrefix(label, "actions.runner.") {
		_ = os.RemoveAll(filepath.Join(home, "Library", "Logs", label))
	}
	return nil
}

// Running reports whether the runner's process is alive.
func (r *Runner) Running() bool {
	out, err := exec.Command("/bin/ps", "-axo", "command=").Output()
	if err != nil {
		return false
	}
	for _, line := range strings.Split(string(out), "\n") {
		if r.Owns(line, "Runner.Listener") {
			return true
		}
	}
	return false
}

// Owns reports whether a process's command line is this runner's copy of
// program: Runner.Listener waits for jobs, and Runner.Worker runs one.
func (r *Runner) Owns(command, program string) bool {
	// Updates move the programs to bin.<version>.
	return strings.HasPrefix(command, r.Dir+"/bin") && strings.Contains(command, "/"+program+" ")
}

// Command runs the runner in the foreground. It gets the few variables a login
// item would, not everything in the user's shell, where jobs could read secrets.
func (r *Runner) Command() (path string, args, env []string) {
	for _, k := range []string{"HOME", "USER", "LOGNAME", "SHELL", "TMPDIR", "PATH", "LANG", "TERM"} {
		if v, ok := os.LookupEnv(k); ok {
			env = append(env, k+"="+v)
		}
	}
	path = filepath.Join(r.Dir, "run.sh")
	return path, []string{path}, env
}

func script(ctx context.Context, dir, name string, args ...string) *exec.Cmd {
	cmd := exec.CommandContext(ctx, filepath.Join(dir, name), args...)
	cmd.Dir = dir
	return cmd
}

// run hides the script's output unless it fails.
func run(cmd *exec.Cmd) error {
	out, err := cmd.CombinedOutput()
	if err != nil {
		return fmt.Errorf("%w\n%s", err, strings.TrimSpace(string(out)))
	}
	return nil
}
