package setup

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"

	"github.com/calinbogdan/runintosh/internal/github"
	"github.com/calinbogdan/runintosh/internal/runner"
)

// Reset executes `runintosh reset` with the arguments after "reset".
func Reset(ctx context.Context, args []string, out io.Writer) error {
	c, err := newCommand(ctx, out)
	if err != nil {
		return err
	}
	return c.reset(args)
}

// reset undoes setup, then deletes the choices init saved. The choices go last,
// so a reset that fails part way can be run again.
func (c command) reset(args []string) error {
	fs := flag.NewFlagSet("runintosh reset", flag.ContinueOnError)
	fs.SetOutput(c.out)
	fs.Usage = func() {
		c.printf("Undo setup and delete your saved choices, so init starts from scratch. Keeps runintosh installed.\n\nUsage: runintosh reset [flags]\n\nFlags:")
		fs.PrintDefaults()
	}
	path := fs.String("config", "", "config `file` (default ~/.config/runintosh/config.json)")
	skipGitHub := fs.Bool("skip-github", false, "remove the runner from this Mac only, and leave it listed on GitHub")
	yes := fs.Bool("yes", false, "don't ask anything; needs gh to be logged in if there is a runner")
	if err := parse(fs, args, path); err != nil {
		return err
	}

	r, err := runner.Load(c.runnerDir())
	if err != nil && !*skipGitHub {
		return fmt.Errorf("%w. To remove it from this Mac anyway, run: runintosh reset --skip-github", err)
	}
	// The file is not parsed, so reset also recovers from a damaged one.
	info, err := os.Lstat(*path)
	hasConfig := err == nil
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	if hasConfig && info.IsDir() {
		return fmt.Errorf("%s is a folder, not a config file", *path)
	}
	_, err = os.Stat(c.dataDir)
	hasData := err == nil
	if !hasConfig && !hasData {
		c.printf("Nothing to reset: this Mac isn't set up, and there are no saved choices.")
		return nil
	}
	if r != nil && !r.HasService() && r.Running() {
		return errors.New("the runner is running in another window; stop it there with Ctrl+C, then run reset again")
	}

	if !*yes {
		if !c.isTTY() {
			return errors.New("reset needs a terminal to confirm; pass --yes instead")
		}
		title := "Delete your saved choices?"
		if r != nil {
			title = "Remove the runner and delete your saved choices?"
			c.printf("This removes the runner %s from %s, and deletes its files on this Mac, including anything its jobs left behind.", r.Name, r.Repo)
		}
		ok, err := c.confirm(title, *path, false)
		if err != nil {
			return err
		}
		if !ok {
			return ErrCancelled
		}
	}

	if r != nil {
		if err := c.removeRunner(r, *skipGitHub, *yes); err != nil {
			return err
		}
	}
	if err := os.RemoveAll(c.runnerDir()); err != nil {
		return err
	}
	if c.mac.KeepsAwake() {
		if err := c.mac.KeepAwake(false); err != nil {
			return fmt.Errorf("letting this Mac sleep again: %w", err)
		}
		c.printf("✓ This Mac can sleep again")
	}
	// Our own copy of gh. Anything else in the folder isn't ours, so it stays.
	if err := os.Remove(filepath.Join(c.dataDir, "gh")); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	_ = os.Remove(c.dataDir)

	if hasConfig {
		if err := os.Remove(*path); err != nil {
			return err
		}
		if dir := filepath.Dir(*path); filepath.Base(dir) == "runintosh" {
			_ = os.Remove(dir) // fails harmlessly if anything else is in it
		}
	}
	if r != nil && c.mac.AutoLoginUser() != "" {
		c.printf("This Mac still logs in automatically. To change that: System Settings > Users & Groups.")
	}
	c.printf("Reset is done. To start again, run: runintosh init")
	return nil
}

func (c command) removeRunner(r *runner.Runner, skipGitHub, yes bool) error {
	if !skipGitHub {
		// Before this Mac, so that a refusal leaves everything working.
		if err := c.unregister(r, yes); err != nil {
			return fmt.Errorf("%w\nNothing on this Mac was changed. To remove the runner from this Mac only, run: runintosh reset --skip-github", err)
		}
		c.printf("✓ Removed the runner from %s", r.Repo)
	}
	if err := r.RemoveService(c.ctx); err != nil {
		return err
	}
	if skipGitHub {
		c.printf("GitHub still lists the runner. Remove it at https://github.com/%s/settings/actions/runners", r.Repo)
	}
	return nil
}

func (c command) unregister(r *runner.Runner, yes bool) error {
	defer c.gh.Close()
	if err := c.logIn(yes); err != nil {
		return err
	}
	all, err := github.Runners(c.gh, r.Repo)
	if err != nil {
		return fmt.Errorf("finding the runner in %s: %w", r.Repo, err)
	}
	for _, got := range all {
		if got.ID != r.ID && (r.ID != 0 || got.Name != r.Name) {
			continue
		}
		if got.Busy {
			return fmt.Errorf("the runner %s is running a job; wait for it to finish", r.Name)
		}
		err := c.gh.API("DELETE", fmt.Sprintf("repos/%s/actions/runners/%d", r.Repo, got.ID), nil, nil)
		if err != nil && !github.IsStatus(err, http.StatusNotFound) {
			return err
		}
	}
	return nil // already gone from GitHub
}
