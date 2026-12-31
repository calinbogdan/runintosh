package status

import (
	"encoding/json"
	"path"
	"slices"
	"strings"
	"time"

	"github.com/calinbogdan/runintosh/internal/ledger"
	"github.com/calinbogdan/runintosh/internal/runner"
)

// Record adds the jobs in the runners' logs to this Mac's history, and returns
// the history. Jobs that are already there are skipped.
func Record(dataDir string) (*ledger.Ledger, error) {
	runners, err := runner.LoadAll(dataDir)
	if err != nil {
		return nil, err
	}
	known, err := ledger.Load(dataDir)
	if err != nil {
		return nil, err
	}
	var jobs []ledger.Job
	for _, r := range runners {
		h := history{tail: tail{}}
		h.update(r.Dir)
		for _, f := range h.done {
			// Without its start, a job can't be priced.
			if f.Started.IsZero() || known.Has(r.ID, f.Name, f.Ended) {
				continue
			}
			j := ledger.Job{
				Runner: r.ID, Name: f.Name, Started: f.Started, Ended: f.Ended,
				OK: f.Result == "Succeeded" || f.Result == "SucceededWithIssues",
			}
			j.Workflow, j.ID = origin(r.Dir, f)
			jobs = append(jobs, j)
		}
	}
	if len(jobs) == 0 {
		return known, nil
	}
	return ledger.Update(dataDir, func(l *ledger.Ledger) { l.Add(jobs...) })
}

// origin finds the workflow file and job key that a finished job came from.
func origin(dir string, f Finished) (workflow, id string) {
	for _, file := range workerLogs(dir, f) {
		if w := readWorker(file); w.job.Name == f.Name {
			return w.workflow, w.id
		}
	}
	return "", ""
}

// workerLogs lists the logs that may be of the worker that ran f, oldest first.
func workerLogs(dir string, f Finished) []string {
	return slices.DeleteFunc(logFiles(dir, workerLog), func(file string) bool {
		// The worker starts right after the listener notes the job.
		t := logTime(file, workerLog)
		return t.Before(f.Started.Add(-3*time.Second)) || t.After(f.Ended)
	})
}

// workflowFile takes ci.yml from me/app/.github/workflows/ci.yml@refs/heads/main.
func workflowFile(ref string) string {
	file, _, _ := strings.Cut(ref, "@")
	if !strings.Contains(file, "/.github/workflows/") {
		return ""
	}
	return path.Base(file)
}

// jobKey reads the job's key from the variables GitHub sent.
func jobKey(variables map[string]json.RawMessage) string {
	var v struct{ Value string }
	_ = json.Unmarshal(variables["system.github.job"], &v)
	return v.Value
}
