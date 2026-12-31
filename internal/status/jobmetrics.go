package status

import (
	"slices"
	"time"

	"go.opentelemetry.io/otel/attribute"

	"github.com/calinbogdan/runintosh/internal/runner"
)

// jobNames says which job a reading is of. Those that couldn't be read are "".
// Branch and step names are left out on purpose.
type jobNames struct{ runner, repo, workflow, job, result string }

func (n jobNames) attributes() []attribute.KeyValue {
	var out []attribute.KeyValue
	for _, a := range [][2]string{{"runner", n.runner}, {"repository", n.repo}, {"workflow", n.workflow}, {"job", n.job}, {"result", n.result}} {
		if a[1] != "" {
			out = append(out, attribute.String(a[0], a[1]))
		}
	}
	return out
}

type runningJob struct {
	jobNames
	usage
}

type endedJob struct {
	jobNames
	at             time.Time
	duration, used time.Duration // used is CPU time; unknown if not all of it was seen
	peak           int64         // unknown if the job was never sampled
}

// follow reads what a runner's listener has logged since the last call. Every
// finished job stays in done until ended takes it.
func (c *collector) follow(r *runner.Runner) *history {
	h := c.history[r.Dir]
	if h == nil {
		h = &history{tail: tail{}}
		c.history[r.Dir] = h
	}
	h.update(r.Dir)
	return h
}

// startJobs notes what the logs already hold, which isn't reported.
func (c *collector) startJobs() {
	c.since = c.now()
	runners, err := runner.LoadAll(c.dataDir)
	if err != nil {
		return // the jobs' end times still tell the old ones apart
	}
	for _, r := range runners {
		// There can be a month of logs; the newest hold a job that is running.
		c.history[r.Dir] = &history{tail: tail{}, first: firstUseful(logFiles(r.Dir, listenerLog), 1)}
		h := c.follow(r)
		// A job can end while this runs. The logs count in whole seconds, so one
		// logged in the starting second is taken to have ended before the start:
		// better missed than sent again by a restarted reporter.
		h.done = slices.DeleteFunc(h.done, func(f Finished) bool { return !f.Ended.After(c.since) })
	}
}

// running reads the job of a busy runner, and adds to what it has used so far.
func (c *collector) running(r *runner.Runner, all []process, p process, at time.Time, timed bool) runningJob {
	h := c.follow(r)
	job := c.job(r, h, all, p, at)
	w := c.workers[r.Dir]
	out := runningJob{jobNames{runner: r.Name, repo: r.Repo, workflow: job.Workflow, job: w.job.Name}, usage{unknown, 0}}
	// The listener's newest job is only this one if it started no later.
	if out.job == "" && h.open != nil && !w.started.Before(h.open.Started.Add(-startSlack)) {
		out.job = h.open.Name
	}

	first := w.seen.IsZero()
	if first {
		w.peak = 0
		if w.started.Before(c.since) {
			w.used = unknown // part of it was used before anyone looked
		}
		c.sampled[r.Dir] = append(c.sampled[r.Dir], w)
	}
	var used time.Duration
	for _, p := range jobTree(all, p) {
		used += max(0, p.used)
		out.memory += p.memory
		// Everything here belongs to the job, so at first its total is the job's.
		if first && w.used != unknown {
			w.used += max(0, p.cpuTime)
		}
	}
	if !first && w.used != unknown {
		w.used += used
	}
	w.seen, w.peak = at, max(w.peak, out.memory)
	if timed {
		out.cpu = c.share(used)
	}
	return out
}

// startSlack is how much earlier than the listener noted a job its worker may
// seem to have started: ps counts in seconds, and takes time to run.
const startSlack = 5 * time.Second

// ranAs reports whether the worker that was sampled could have run job j.
func (w *worker) ranAs(j Finished) bool {
	return !j.Started.IsZero() &&
		!w.started.Before(j.Started.Add(-startSlack)) && !w.started.After(j.Started.Add(2*startSlack)) &&
		!j.Started.After(w.seen.Add(time.Second)) && // seen before the job began
		(j.Ended.IsZero() || !w.seen.After(j.Ended.Add(time.Second))) && // or after it ended
		(w.job.Name == "" || w.job.Name == j.Name)
}

// ended lists the jobs that finished since the last call. at is when the last
// sample was taken.
func (c *collector) ended(at time.Time) []endedJob {
	runners, err := runner.LoadAll(c.dataDir)
	if err != nil {
		return nil
	}
	var out []endedJob
	for _, r := range runners {
		h := c.follow(r)
		jobs := h.done
		h.done = nil
		all := jobs
		if h.open != nil {
			all = append(slices.Clip(jobs), *h.open)
		}
		for _, f := range jobs {
			// The logs count in seconds. A runner added since the start can
			// bring older jobs, and without a start there is nothing to report.
			if f.Ended.Before(c.since.Truncate(time.Second)) || f.Started.IsZero() {
				continue
			}
			j := endedJob{
				jobNames: jobNames{r.Name, r.Repo, workflowName(r.Dir, f), f.Name, f.Result},
				at:       f.Ended, duration: f.Ended.Sub(f.Started), used: unknown, peak: unknown,
			}
			// A worker's figures count only if it can't be any other job's.
			var mine []*worker
			for _, w := range c.sampled[r.Dir] {
				if w.ranAs(f) && !slices.ContainsFunc(all, func(o Finished) bool { return o != f && w.ranAs(o) }) {
					mine = append(mine, w)
				}
			}
			if len(mine) == 1 {
				j.used, j.peak = mine[0].used, mine[0].peak
			}
			out = append(out, j)
		}
		// With no job open, a worker that is gone has nothing left to end.
		if h.open == nil {
			c.sampled[r.Dir] = slices.DeleteFunc(c.sampled[r.Dir], func(w *worker) bool { return !w.seen.Equal(at) })
		}
	}
	return out
}

// workflowName reads a finished job's workflow from its worker's log. It returns
// "" unless that log can be told apart and names the same job.
func workflowName(dir string, f Finished) string {
	var file string
	for _, path := range workerLogs(dir, f) {
		// The worker starts just after the job is noted; a later log in the
		// same span is the next job's.
		file = path
		if !logTime(path, workerLog).Before(f.Started) {
			break
		}
	}
	if file == "" {
		return ""
	}
	if w := readWorker(file); w.job.Name == f.Name {
		return w.job.Workflow
	}
	return ""
}
