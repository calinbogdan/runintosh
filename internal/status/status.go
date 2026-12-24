// Package status shows what this Mac's runners are doing. It only reads the
// runners' files and the process list, so it needs no GitHub login.
package status

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"runtime"
	"slices"
	"time"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/calinbogdan/runintosh/internal/config"
	"github.com/calinbogdan/runintosh/internal/prompt"
	"github.com/calinbogdan/runintosh/internal/runner"
)

const (
	refreshEvery = 2 * time.Second
	keepFinished = 3
)

type state string

const (
	busy    state = "busy"
	idle    state = "idle"
	stopped state = "stopped"
)

// Runner is one of this Mac's runners. Job is set only while it is busy.
type Runner struct {
	Name, Repo string
	State      state
	Job        *Job
}

// Snapshot is the state of this Mac at one moment.
type Snapshot struct {
	At       time.Time
	Mac      Mac
	Runners  []Runner
	Finished []Finished // newest first
}

// collector takes snapshots, remembering how far it has read each log.
type collector struct {
	dataDir   string
	cores     int
	now       func() time.Time
	processes func(context.Context) ([]process, error)
	history   map[string]*history // by runner folder
	workers   map[string]*worker
}

func newCollector(dataDir string) *collector {
	return &collector{
		dataDir: dataDir, cores: runtime.NumCPU(), now: time.Now, processes: processes,
		history: map[string]*history{}, workers: map[string]*worker{},
	}
}

func (c *collector) snapshot(ctx context.Context) (Snapshot, error) {
	runners, err := runner.LoadAll(c.dataDir)
	if err != nil {
		return Snapshot{}, err
	}
	if len(runners) == 0 {
		return Snapshot{}, errors.New("this Mac has no runner yet; run: runintosh init")
	}
	all, err := c.processes(ctx)
	if err != nil {
		return Snapshot{}, err
	}
	s := Snapshot{At: c.now(), Mac: macUsage(ctx, all, c.cores, c.dataDir)}
	for _, r := range runners {
		h := c.history[r.Dir]
		if h == nil {
			h = &history{}
			c.history[r.Dir] = h
		}
		h.update(r.Dir)
		for _, f := range h.done {
			f.Runner = r.Name
			s.Finished = append(s.Finished, f)
		}

		out := Runner{Name: r.Name, Repo: r.Repo, State: stopped}
		for _, p := range all {
			if r.Owns(p.command, "Runner.Worker") {
				out.State, out.Job = busy, c.job(r, h, all, p, s.At)
				break
			}
			if r.Owns(p.command, "Runner.Listener") {
				out.State = idle
			}
		}
		s.Runners = append(s.Runners, out)
	}
	slices.SortStableFunc(s.Finished, func(a, b Finished) int { return b.Ended.Compare(a.Ended) })
	s.Finished = s.Finished[:min(keepFinished, len(s.Finished))]
	return s, nil
}

func (c *collector) job(r *runner.Runner, h *history, all []process, p process, now time.Time) *Job {
	w := c.workers[r.Dir]
	if w == nil || w.pid != p.pid {
		w = &worker{pid: p.pid, started: now.Add(-p.age), tail: tail{}}
		c.workers[r.Dir] = w
	}
	w.update(r.Dir)
	job := w.job
	job.Started = w.started
	if job.Name == "" && h.open != nil {
		job.Name = h.open.Name
	}
	if job.Repo == "" {
		job.Repo = r.Repo
	}
	cpu, memory := jobUsage(all, p)
	job.CPU, job.Memory = min(100, cpu/float64(c.cores)), memory
	return &job
}

// Run executes `runintosh status` with the arguments after "status".
func Run(ctx context.Context, args []string, out io.Writer) error {
	fs := flag.NewFlagSet("status", flag.ContinueOnError)
	fs.SetOutput(out)
	once := fs.Bool("once", false, "print the status once instead of refreshing it")
	fs.Usage = func() {
		fmt.Fprint(out, "Watch this Mac's runners and the jobs they're running. Press q to quit.\n\nUsage: runintosh status [--once]\n\n")
		fs.PrintDefaults()
	}
	if err := fs.Parse(args); err != nil {
		return err
	}
	if fs.NArg() > 0 {
		return fmt.Errorf("unexpected argument %q", fs.Arg(0))
	}
	if runtime.GOOS != "darwin" {
		return errors.New("runintosh only runs on macOS")
	}
	dir, err := config.DataDir()
	if err != nil {
		return err
	}
	c := newCollector(dir)
	// Before taking over the screen, so that errors stay readable.
	first, err := c.snapshot(ctx)
	if err != nil {
		return err
	}
	if *once || !prompt.IsTTY() {
		fmt.Fprintln(out, view(first))
		return nil
	}
	_, err = tea.NewProgram(&live{ctx: ctx, collector: c, last: first},
		tea.WithContext(ctx), tea.WithOutput(out), tea.WithAltScreen()).Run()
	if errors.Is(err, tea.ErrInterrupted) {
		return nil // Ctrl+C is a normal way to leave
	}
	return err
}
