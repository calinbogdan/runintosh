// Package status shows what this Mac's runners are doing, and records the jobs
// they finish. It reads only the runners' files and the process list, so it
// needs no GitHub login.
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
	"github.com/calinbogdan/runintosh/internal/ledger"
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
	// Savings is nil if the history can't be read.
	Savings *ledger.Summary
	// load is set only in the reporter's samples.
	load load
}

// collector takes snapshots, remembering how far it has read each log.
type collector struct {
	dataDir   string
	cores     int
	now       func() time.Time
	processes func(context.Context) ([]process, error)
	history   map[string]*history // by runner folder
	workers   map[string]*worker
	ledger    *ledger.Ledger
	recorded  Finished // the newest finished job when the ledger was read
	cpuTicks  func() ([4]uint32, bool)
	// replaced says when the reporter must end for a new version to start.
	replaced func() bool
	ticks    *[4]uint32 // the previous reading of cpuTicks
	// What each process had used at the reporter's previous sample, and when.
	previous map[int]time.Duration
	measured time.Time
	elapsed  time.Duration // between the last two samples
	// When the reporter started, and the workers it has sampled, by runner
	// folder, whose jobs haven't been reported.
	since   time.Time
	sampled map[string][]*worker
}

func newCollector(dataDir string) *collector {
	return &collector{
		dataDir: dataDir, cores: runtime.NumCPU(), now: time.Now, processes: processes, cpuTicks: cpuTicks,
		history: map[string]*history{}, workers: map[string]*worker{}, sampled: map[string][]*worker{},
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
			h = &history{keep: keepFinished}
			c.history[r.Dir] = h
		}
		h.update(r.Dir)
		for _, f := range h.done {
			f.Runner = r.Name
			s.Finished = append(s.Finished, f)
		}

		state, _, w := find(r, all)
		out := Runner{Name: r.Name, Repo: r.Repo, State: state}
		if w != nil {
			out.Job = c.job(r, h, all, *w, s.At)
		}
		s.Runners = append(s.Runners, out)
	}
	slices.SortStableFunc(s.Finished, func(a, b Finished) int { return b.Ended.Compare(a.Ended) })
	s.Finished = s.Finished[:min(keepFinished, len(s.Finished))]
	// Reading every log is slow, so only do it when a job has finished.
	var newest Finished
	if len(s.Finished) > 0 {
		newest = s.Finished[0]
	}
	if c.ledger == nil || c.recorded != newest {
		if l, err := Record(c.dataDir); err == nil {
			c.ledger, c.recorded = l, newest
		}
	}
	if c.ledger != nil {
		sum := c.ledger.Summary(s.At.Local())
		s.Savings = &sum
	}
	return s, nil
}

// find returns what a runner is doing, and its listener and worker if they run.
func find(r *runner.Runner, all []process) (s state, listener, worker *process) {
	s = stopped
	for i := range all {
		switch p := &all[i]; {
		case r.Owns(p.command, "Runner.Worker"):
			s, worker = busy, p
		case r.Owns(p.command, "Runner.Listener"):
			listener = p
			if s == stopped {
				s = idle
			}
		}
	}
	return s, listener, worker
}

func (c *collector) job(r *runner.Runner, h *history, all []process, p process, now time.Time) *Job {
	w := c.workers[r.Dir]
	// A later job's worker can be given the same process ID.
	if w == nil || w.pid != p.pid || now.Add(-p.age).Sub(w.started) > startSlack ||
		// Born since the reporter last saw the worker with this ID.
		!w.seen.IsZero() && now.Add(-p.age).After(w.seen.Add(time.Second)) {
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
