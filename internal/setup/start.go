package setup

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"os/exec"
	"slices"
	"sync"
	"syscall"

	"github.com/calinbogdan/runintosh/internal/runner"
)

// Start executes `runintosh start`, which runs the runners until Ctrl+C.
func Start(ctx context.Context, args []string, out io.Writer) error {
	c, err := newCommand(ctx, out)
	if err != nil {
		return err
	}
	return c.start(args)
}

func (c command) start(args []string) error {
	if len(args) > 0 {
		if slices.Contains([]string{"-h", "-help", "--help"}, args[0]) {
			c.printf("Run this Mac's runners in this window until you press Ctrl+C.\n\nUsage: runintosh start")
			return nil
		}
		return fmt.Errorf("unexpected argument %q", args[0])
	}
	all, err := runner.LoadAll(c.dataDir)
	if err != nil {
		return err
	}
	if len(all) == 0 {
		return errors.New("this Mac has no runner yet; run: runintosh setup")
	}
	var here []*runner.Runner
	for _, r := range all {
		switch {
		case r.Running():
			c.printf("%s is already running.", r.Name)
		case r.HasService():
			if err := r.AddService(c.ctx); err != nil {
				return err
			}
			c.printf("Started %s in the background.", r.Name)
		default:
			here = append(here, r)
		}
	}
	if len(here) == 0 {
		return nil
	}
	c.printf("Running up to %d at once, for %s. Press Ctrl+C to stop.", len(here), here[0].Repo)
	ctx, stop := context.WithCancel(c.ctx)
	defer stop()
	go c.keepRecording(ctx)
	err = c.foreground(here)
	c.record()
	return err
}

// foreground runs the runners side by side and waits for all of them.
func (c command) foreground(all []*runner.Runner) error {
	var wg sync.WaitGroup
	var mu sync.Mutex // guards c.out
	errs := make([]error, len(all))
	for i, r := range all {
		path, args, env := r.Command()
		cmd := &exec.Cmd{Path: path, Args: args, Env: env, Dir: r.Dir}
		// Its own group, so that each runner is told to stop exactly once and
		// can first finish cancelling its job.
		cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
		output, w := io.Pipe()
		cmd.Stdout, cmd.Stderr = w, w
		wg.Add(2)
		go func() {
			defer wg.Done()
			lines := bufio.NewReader(output)
			for {
				line, err := lines.ReadString('\n')
				if line != "" {
					mu.Lock()
					if len(all) > 1 {
						fmt.Fprintf(c.out, "[%s] ", r.Name)
					}
					fmt.Fprint(c.out, line)
					mu.Unlock()
				}
				if err != nil {
					return
				}
			}
		}()
		go func() {
			defer wg.Done()
			defer w.Close()
			if err := cmd.Start(); err != nil {
				errs[i] = fmt.Errorf("starting %s: %w", r.Name, err)
				return
			}
			stop := context.AfterFunc(c.ctx, func() { _ = syscall.Kill(-cmd.Process.Pid, syscall.SIGINT) })
			defer stop()
			if err := cmd.Wait(); err != nil && c.ctx.Err() == nil {
				errs[i] = fmt.Errorf("%s stopped: %w", r.Name, err)
			}
		}()
	}
	wg.Wait()
	return errors.Join(errs...)
}
