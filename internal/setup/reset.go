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
	"time"

	"github.com/calinbogdan/runintosh/internal/config"
	"github.com/calinbogdan/runintosh/internal/github"
	"github.com/calinbogdan/runintosh/internal/ledger"
	"github.com/calinbogdan/runintosh/internal/runner"
	"github.com/calinbogdan/runintosh/internal/status"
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

	all, err := runner.LoadAll(c.dataDir)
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
	_, err = os.Lstat(config.HeadersPath(*path))
	hasKey := err == nil
	if !hasConfig && !hasData && !hasKey {
		c.printf("Nothing to reset: this Mac isn't set up, and there are no saved choices.")
		return nil
	}
	for _, r := range all {
		if !r.HasService() && r.Running() {
			return errors.New("the runner is running in another window; stop it there with Ctrl+C, then run reset again")
		}
	}

	if !*yes {
		if !c.isTTY() {
			return errors.New("reset needs a terminal to confirm; pass --yes instead")
		}
		title := "Delete your saved choices?"
		if len(all) > 0 {
			title = "Remove the runner and delete your saved choices?"
			if len(all) > 1 {
				title = "Remove the runners and delete your saved choices?"
			}
			c.printf("This removes %s from %s, and deletes their files on this Mac, including anything jobs left behind.", runners(len(all)), all[0].Repo)
		}
		if l := c.record(); l != nil && len(l.Jobs) > 0 {
			s := l.Summary(time.Now())
			c.printf("This also deletes the history of this Mac's jobs, which would have cost about %s on GitHub Actions.", ledger.Dollars(s.AllTime))
		}
		ok, err := c.confirm(title, *path, false)
		if err != nil {
			return err
		}
		if !ok {
			return ErrCancelled
		}
	}

	if len(all) > 0 {
		if err := c.removeRunners(all, *skipGitHub, *yes); err != nil {
			return err
		}
	}
	if err := c.stopReporting(); err != nil {
		return err
	}
	// Unfinished or unreadable installs.
	left, err := runner.Dirs(c.dataDir)
	if err != nil {
		return err
	}
	for _, n := range left {
		if err := os.RemoveAll(runner.Dir(c.dataDir, n)); err != nil {
			return err
		}
	}
	if err := c.forgetJobs(); err != nil {
		return err
	}
	if c.mac.KeepsAwake() {
		if err := c.mac.KeepAwake(false); err != nil {
			return fmt.Errorf("letting this Mac sleep again: %w", err)
		}
		c.printf("✓ This Mac can sleep again")
	}
	if err := status.Forget(c.dataDir); err != nil {
		return err
	}
	if err := config.SaveHeaders(*path, ""); err != nil {
		return err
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
	}
	if dir := filepath.Dir(*path); (hasConfig || hasKey) && filepath.Base(dir) == "runintosh" {
		_ = os.Remove(dir) // fails harmlessly if anything else is in it
	}
	if len(all) > 0 && c.mac.AutoLoginUser() != "" {
		c.printf("This Mac still logs in automatically. To change that: System Settings > Users & Groups.")
	}
	c.printf("Reset is done. To start again, run: runintosh init")
	return nil
}

func (c command) removeRunners(all []*runner.Runner, skipGitHub, yes bool) error {
	if !skipGitHub {
		// Before this Mac, so that a refusal leaves everything working.
		err := func() error {
			defer c.gh.Close()
			if err := c.logIn(yes); err != nil {
				return err
			}
			return c.unregister(all)
		}()
		if err != nil {
			return fmt.Errorf("%w\nNothing on this Mac was changed. To remove the runner from this Mac only, run: runintosh reset --skip-github", err)
		}
		c.printf("✓ Removed %s from %s", runners(len(all)), all[0].Repo)
	}
	if err := c.stopReporting(); err != nil {
		return err
	}
	for _, r := range all {
		if err := c.removeFromMac(r); err != nil {
			return err
		}
	}
	if skipGitHub {
		c.printf("GitHub still lists %s. Remove them at https://github.com/%s/settings/actions/runners", runners(len(all)), all[0].Repo)
	}
	return nil
}

func (c command) removeFromMac(r *runner.Runner) error {
	if err := r.RemoveService(c.ctx); err != nil {
		return err
	}
	return os.RemoveAll(r.Dir)
}

// unregister removes the runners, which share a repository, from GitHub. It
// removes none of them if one is busy.
func (c command) unregister(all []*runner.Runner) error {
	repo := all[0].Repo
	listed, err := github.Runners(c.gh, repo)
	if err != nil {
		return fmt.Errorf("finding the runners of %s: %w", repo, err)
	}
	var ids []int64 // without any that are already gone
	for _, r := range all {
		for _, got := range listed {
			if got.ID != r.ID && (r.ID != 0 || got.Name != r.Name) {
				continue
			}
			if got.Busy {
				return fmt.Errorf("the runner %s is running a job; wait for it to finish", r.Name)
			}
			ids = append(ids, got.ID)
		}
	}
	for _, id := range ids {
		err := c.gh.API("DELETE", fmt.Sprintf("repos/%s/actions/runners/%d", repo, id), nil, nil)
		if err != nil && !github.IsStatus(err, http.StatusNotFound) {
			return err
		}
	}
	return nil
}
