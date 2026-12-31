package status

import (
	"bytes"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"
)

// The runner describes its jobs only in its own log files, in _diag. GitHub
// doesn't document their format, so anything not found is left empty. Checked
// against actions/runner v2.339.0.

// Job is a running job. Fields the logs don't give are empty.
type Job struct {
	Name, Repo, Workflow, Branch, Step string
	Started                            time.Time
	// CPU is a percentage of the whole Mac.
	CPU    float64
	Memory int64
}

// Finished is a job that ended. Started is zero if unknown.
type Finished struct {
	Name, Result, Runner string
	Started, Ended       time.Time
}

const (
	listenerLog = "Runner_"
	workerLog   = "Worker_"
)

// logFiles lists a runner's logs of one kind, oldest first.
func logFiles(dir, prefix string) []string {
	files, _ := filepath.Glob(filepath.Join(dir, "_diag", prefix+"*-utc.log"))
	slices.Sort(files) // the names hold the time
	return files
}

// logTime is when a log file was started, or zero.
func logTime(path, prefix string) time.Time {
	name := strings.TrimPrefix(filepath.Base(path), prefix)
	t, _ := time.Parse("20060102-150405", strings.TrimSuffix(name, "-utc.log"))
	return t
}

// tail remembers how far each log was read, so refreshing reads only new lines.
type tail map[string]int64

func (t tail) read(path string, line func(string)) {
	f, err := os.Open(path)
	if err != nil {
		return // deleted since it was listed
	}
	defer f.Close()
	if _, err := f.Seek(t[path], io.SeekStart); err != nil {
		return
	}
	data, _ := io.ReadAll(f)
	// Leave a line that is still being written for next time.
	data = data[:bytes.LastIndexByte(data, '\n')+1]
	t[path] += int64(len(data))
	for l := range bytes.Lines(data) {
		line(strings.TrimRight(string(l), "\r\n"))
	}
}

// history follows the log of Runner.Listener, which notes each job's start and result.
type history struct {
	tail  tail
	first string // the oldest log worth reading
	keep  int    // how many finished jobs to remember; 0 means all
	// open is the job that started last, if it hasn't ended.
	open *Finished
	done []Finished
}

var listenerLine = regexp.MustCompile(`WRITE LINE: (\d{4}-\d\d-\d\d \d\d:\d\d:\d\dZ): (Running job: |Job )(.*)$`)

func (h *history) update(dir string) {
	files := logFiles(dir, listenerLog)
	if h.tail == nil {
		h.tail = tail{}
		h.first = firstUseful(files, h.keep)
	}
	for _, f := range files {
		if f >= h.first {
			h.tail.read(f, h.line)
		}
	}
}

// firstUseful finds where to start for the newest jobs, as there can be a
// month of logs.
func firstUseful(files []string, keep int) string {
	if keep == 0 {
		return ""
	}
	found := 0
	for i := len(files) - 1; i >= 0; i-- {
		data, _ := os.ReadFile(files[i])
		found += bytes.Count(data, []byte(" completed with result: "))
		// More than needed, because the oldest job may have started a file earlier.
		if found > keep {
			return files[i]
		}
	}
	return ""
}

func (h *history) line(l string) {
	if !strings.Contains(l, "WRITE LINE: ") {
		return // most lines; the pattern is slow over a month of logs
	}
	m := listenerLine.FindStringSubmatch(l)
	if m == nil {
		return
	}
	at, err := time.Parse("2006-01-02 15:04:05Z", m[1])
	if err != nil {
		return
	}
	if m[2] == "Running job: " {
		h.open = &Finished{Name: m[3], Started: at}
		return
	}
	const sep = " completed with result: "
	i := strings.LastIndex(m[3], sep)
	if i < 0 {
		return
	}
	job := Finished{Name: m[3][:i], Result: m[3][i+len(sep):], Ended: at}
	if h.open != nil && h.open.Name == job.Name {
		job.Started = h.open.Started
		h.open = nil
	}
	h.done = append(h.done, job)
	if h.keep > 0 {
		h.done = h.done[max(0, len(h.done)-h.keep):]
	}
}

// worker follows the log of one Runner.Worker, the process that runs one job.
type worker struct {
	pid     int
	started time.Time
	tail    tail
	job     Job
	// The workflow's file name and the job's key in it.
	workflow, id string
	// message collects the job's description while reading it; nil otherwise.
	message []byte
	// What the reporter has sampled of the job: when it last did, the CPU time
	// used, and the most memory held.
	seen time.Time
	used time.Duration
	peak int64
}

var (
	logHeader = regexp.MustCompile(`^\[\d{4}-\d\d-\d\d \d\d:\d\d:\d\dZ `)
	stepLine  = regexp.MustCompile(` StepsRunner\] Processing step: DisplayName='(.*?)'?$`)
)

// readWorker reads the whole of one worker's log.
func readWorker(file string) *worker {
	w := &worker{tail: tail{}}
	w.tail.read(file, w.line)
	return w
}

func (w *worker) update(dir string) {
	for _, f := range logFiles(dir, workerLog) {
		// Older logs belong to earlier jobs. ps rounds the start to a second.
		if !logTime(f, workerLog).Before(w.started.Add(-3 * time.Second)) {
			w.tail.read(f, w.line)
		}
	}
}

func (w *worker) line(l string) {
	if w.message != nil {
		if !logHeader.MatchString(l) {
			w.message = append(w.message, l...)
			if l == "}" {
				w.describe(w.message)
				w.message = nil
			}
			return
		}
		w.message = nil
	}
	if strings.HasSuffix(l, " Worker] Job message:") {
		w.message = []byte{}
	} else if m := stepLine.FindStringSubmatch(l); m != nil {
		w.job.Step = m[1]
	} else if strings.HasSuffix(l, " JobRunner] Finalize job.") {
		w.job.Step = "Finishing up"
	}
}

// describe reads the job GitHub sent. The runner has already masked its secrets,
// which can leave it unreadable.
func (w *worker) describe(message []byte) {
	var m struct {
		JobDisplayName string
		Variables      map[string]json.RawMessage
		ContextData    struct {
			GitHub struct {
				D []struct {
					K string
					V json.RawMessage
				}
			}
		}
	}
	if json.Unmarshal(message, &m) != nil {
		return
	}
	github := map[string]string{}
	for _, e := range m.ContextData.GitHub.D {
		var s string
		if json.Unmarshal(e.V, &s) == nil {
			github[e.K] = s
		}
	}
	w.job.Name = m.JobDisplayName
	w.workflow, w.id = workflowFile(github["workflow_ref"]), jobKey(m.Variables)
	w.job.Repo = github["repository"]
	w.job.Workflow = github["workflow"]
	// For a pull request, ref_name is a merge ref such as 12/merge.
	for _, b := range []string{github["head_ref"], github["ref_name"], strings.TrimPrefix(github["ref"], "refs/heads/")} {
		if b != "" {
			w.job.Branch = b
			break
		}
	}
}
