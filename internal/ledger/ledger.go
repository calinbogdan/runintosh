// Package ledger remembers the jobs this Mac has finished, and works out what
// they would have cost on GitHub's own runners. The runner deletes its logs
// after 30 days, so they can't give an all-time total.
package ledger

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"syscall"
	"time"
)

const (
	fileName = "history.json"
	lockName = "history.lock"
	version  = 1

	// minRuns is how many runs on GitHub make a duration worth comparing with.
	minRuns = 3
)

// Job is a finished job. Workflow and ID are empty if the logs didn't say.
type Job struct {
	Runner   int64     `json:"runner"`             // GitHub's ID for the runner here
	Workflow string    `json:"workflow,omitempty"` // file name, such as ci.yml
	ID       string    `json:"id,omitempty"`       // its key in the workflow file
	Name     string    `json:"name"`               // as GitHub shows it, with any matrix values
	OK       bool      `json:"ok"`
	Started  time.Time `json:"started"`
	Ended    time.Time `json:"ended"`

	// Rate is saved so that a price change leaves past totals alone.
	Rate int64 `json:"rate"`
	// Guessed means that the runner it used before isn't known.
	Guessed bool `json:"guessed,omitempty"`
	// Usual is how long the job took on GitHub, or 0 if unknown.
	Usual time.Duration `json:"usual,omitempty"`
}

// Before describes how a job ran on GitHub's runners.
type Before struct {
	Workflow string        `json:"workflow"`
	Name     string        `json:"name"`
	Label    string        `json:"label"`
	Median   time.Duration `json:"median"`
	Runs     int           `json:"runs"`
}

// Moved is a job that runintosh moved here.
type Moved struct {
	Workflow string `json:"workflow"`
	ID       string `json:"id"`
	Label    string `json:"label"`
}

// Ledger is the saved history. Read it with Load and change it with Update.
type Ledger struct {
	Version int      `json:"version"`
	Jobs    []Job    `json:"jobs"`
	Before  []Before `json:"before"`
	Moved   []Moved  `json:"moved"`
}

// Load reads the history in dataDir. A Mac without any has an empty one.
func Load(dataDir string) (*Ledger, error) {
	l := &Ledger{Version: version}
	path := filepath.Join(dataDir, fileName)
	data, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return l, nil
	}
	if err != nil {
		return nil, err
	}
	if err := json.Unmarshal(data, l); err != nil {
		return nil, fmt.Errorf("reading %s: %w", path, err)
	}
	if l.Version != version {
		return nil, fmt.Errorf("%s has version %d; this runintosh reads version %d", path, l.Version, version)
	}
	return l, nil
}

// Update changes the history. The lock is needed because the login item, status
// and setup can all be recording at once. dataDir must exist.
func Update(dataDir string, change func(*Ledger)) (*Ledger, error) {
	lock, err := os.OpenFile(filepath.Join(dataDir, lockName), os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return nil, err
	}
	defer lock.Close() // which unlocks it
	if err := syscall.Flock(int(lock.Fd()), syscall.LOCK_EX); err != nil {
		return nil, err
	}
	l, err := Load(dataDir)
	if err != nil {
		return nil, err
	}
	before, err := json.Marshal(l)
	if err != nil {
		return nil, err
	}
	change(l)
	after, err := json.Marshal(l)
	if err != nil || string(before) == string(after) {
		return l, err
	}
	tmp, err := os.CreateTemp(dataDir, ".history-*")
	if err != nil {
		return nil, err
	}
	defer os.Remove(tmp.Name())
	_, err = tmp.Write(after)
	if err := errors.Join(err, tmp.Close()); err != nil {
		return nil, err
	}
	return l, os.Rename(tmp.Name(), filepath.Join(dataDir, fileName))
}

// Remove deletes the history.
func Remove(dataDir string) error {
	// An interrupted Update can leave its temporary file.
	files, _ := filepath.Glob(filepath.Join(dataDir, ".history-*"))
	for _, file := range append(files, filepath.Join(dataDir, fileName), filepath.Join(dataDir, lockName)) {
		if err := os.Remove(file); err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
	}
	return nil
}

// Has reports whether a runner's job that ended at this moment is recorded.
func (l *Ledger) Has(runner int64, name string, ended time.Time) bool {
	for _, j := range slices.Backward(l.Jobs) { // it is usually a recent one
		if j.Runner == runner && j.Name == name && j.Ended.Equal(ended) {
			return true
		}
	}
	return false
}

// Add records jobs, skipping any it already has.
func (l *Ledger) Add(jobs ...Job) {
	for _, j := range jobs {
		if l.Has(j.Runner, j.Name, j.Ended) {
			continue
		}
		j.Rate, j.Guessed = macRate, true
		l.price(&j)
		l.Jobs = append(l.Jobs, j)
	}
}

// Learn saves how jobs ran before they moved, and fills in what was missing
// from jobs already recorded.
func (l *Ledger) Learn(before []Before, moved []Moved) {
	for _, b := range before {
		i := slices.IndexFunc(l.Before, func(old Before) bool { return old.Workflow == b.Workflow && old.Name == b.Name })
		if i < 0 {
			l.Before = append(l.Before, b)
		} else if b.Runs >= l.Before[i].Runs {
			l.Before[i] = b
		}
	}
	for _, m := range moved {
		i := slices.IndexFunc(l.Moved, func(old Moved) bool { return old.Workflow == m.Workflow && old.ID == m.ID })
		if i < 0 {
			l.Moved = append(l.Moved, m)
		} else {
			l.Moved[i] = m
		}
	}
	for i := range l.Jobs {
		l.price(&l.Jobs[i])
	}
}

// price fills in what isn't known yet, and never changes what is.
func (l *Ledger) price(j *Job) {
	if j.Workflow == "" {
		return
	}
	use := func(label string) {
		if rate, ok := rateOf(label); ok && j.Guessed {
			j.Rate, j.Guessed = rate, false
		}
	}
	for _, b := range l.Before {
		if b.Workflow == j.Workflow && b.Name == j.Name {
			use(b.Label)
			if j.Usual == 0 && b.Runs >= minRuns {
				j.Usual = b.Median
			}
		}
	}
	for _, m := range l.Moved {
		if m.Workflow == j.Workflow && m.ID == j.ID {
			use(m.Label)
		}
	}
}

// Unknown lists the workflows with jobs whose earlier runner isn't known, and
// when the first of those jobs started here.
func (l *Ledger) Unknown() map[string]time.Time {
	out := map[string]time.Time{}
	for _, j := range l.Jobs {
		if !j.Guessed || j.Workflow == "" {
			continue
		}
		if first, ok := out[j.Workflow]; !ok || j.Started.Before(first) {
			out[j.Workflow] = j.Started
		}
	}
	return out
}

// Summary compares this Mac with GitHub's runners. Costs are in thousandths of
// a dollar.
type Summary struct {
	Month, AllTime               int64
	MonthGuessed, AllTimeGuessed bool
	// Faster is how much less running time this month's jobs took here. It
	// covers only the Compared jobs, which leaves out those that failed.
	Faster   time.Duration
	Compared int
}

// Summary adds up the history. Months follow now's time zone.
func (l *Ledger) Summary(now time.Time) Summary {
	var s Summary
	month := time.Date(now.Year(), now.Month(), 1, 0, 0, 0, 0, now.Location())
	for _, j := range l.Jobs {
		took, compare := j.Ended.Sub(j.Started), j.OK && j.Usual > 0
		billed := took
		if compare {
			billed = j.Usual
		}
		dollars := cost(billed, j.Rate)
		s.AllTime += dollars
		s.AllTimeGuessed = s.AllTimeGuessed || j.Guessed
		if j.Ended.Before(month) {
			continue
		}
		s.Month += dollars
		s.MonthGuessed = s.MonthGuessed || j.Guessed
		if compare {
			s.Faster += j.Usual - took
			s.Compared++
		}
	}
	return s
}

// Dollars formats a cost.
func Dollars(thousandths int64) string {
	return fmt.Sprintf("$%.2f", float64(thousandths)/1000)
}
