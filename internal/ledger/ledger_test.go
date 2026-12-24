package ledger

import (
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"
)

var start = time.Date(2026, 12, 10, 9, 0, 0, 0, time.UTC)

func job(name string, took time.Duration) Job {
	return Job{Runner: 7, Workflow: "ci.yml", ID: "build", Name: name, OK: true, Started: start, Ended: start.Add(took)}
}

func TestRates(t *testing.T) {
	for label, want := range map[string]int64{
		"macos-latest": 62, "macOS-15": 62, "macos-26-intel": 62, "macos-15-large": 77, "macos-latest-xlarge": 102,
		"ubuntu-latest": 6, "ubuntu-24.04-arm": 5, "ubuntu-slim": 2, "windows-2025": 10,
		// Names an organisation gave its own larger runners.
		"ubuntu-latest-16-cores": 0, "macos-fast": 0, "": 0,
	} {
		if got, ok := rateOf(label); got != want || ok != (want > 0) {
			t.Errorf("%q: got %d, want %d", label, got, want)
		}
	}
}

func TestCostRoundsUpEachJob(t *testing.T) {
	for took, want := range map[time.Duration]int64{0: 62, time.Second: 62, time.Minute: 62, 200 * time.Second: 248} {
		if got := cost(took, 62); got != want {
			t.Errorf("%s: got %d, want %d", took, got, want)
		}
	}
}

func TestSummary(t *testing.T) {
	l := &Ledger{}
	l.Learn([]Before{
		{Workflow: "ci.yml", Name: "test (1)", Label: "ubuntu-latest", Median: 5 * time.Minute, Runs: 3},
		{Workflow: "ci.yml", Name: "rare", Label: "ubuntu-latest", Median: time.Hour, Runs: 2},
	}, []Moved{{Workflow: "ci.yml", ID: "build", Label: "macos-15"}})

	known, failed, rare := job("test (1)", 2*time.Minute), job("test (1)", 3*time.Minute), job("rare", time.Minute)
	failed.OK = false
	old := job("never on GitHub", time.Minute)
	old.Started, old.Ended = old.Started.AddDate(0, -1, 0), old.Ended.AddDate(0, -1, 0)
	l.Add(known, failed, rare, old)
	l.Add(known) // again

	// 5 usual minutes, 3 real ones and 1 real one on Linux; last month, 1 on a Mac.
	want := Summary{Month: 5*6 + 3*6 + 6, AllTime: 9*6 + 62, Faster: 3 * time.Minute, Compared: 1}
	if got := l.Summary(start); got != want {
		t.Errorf("got  %+v\nwant %+v", got, want)
	}
}

func TestLearnFillsGapsButKeepsPrices(t *testing.T) {
	l := &Ledger{}
	guess, priced := job("a", time.Minute), job("b", time.Minute)
	priced.ID = "other"
	l.Learn(nil, []Moved{{Workflow: "ci.yml", ID: "other", Label: "ubuntu-latest"}})
	l.Add(guess, priced)
	if s := l.Summary(start); s.Month != 62+6 || !s.MonthGuessed {
		t.Fatalf("got %+v", s)
	}
	if first := l.Unknown()["ci.yml"]; !first.Equal(start) {
		t.Fatalf("unknown since %s", first)
	}
	l.Jobs[1].Rate = 9 // an older price
	l.Learn([]Before{{Workflow: "ci.yml", Name: "a", Label: "ubuntu-latest", Median: time.Minute, Runs: 9}}, nil)
	if s := l.Summary(start); s.Month != 6+9 || s.MonthGuessed || len(l.Unknown()) != 0 {
		t.Fatalf("got %+v", s)
	}
}

func TestUpdatesDoNotOverwriteEachOther(t *testing.T) {
	dir := t.TempDir()
	var wg sync.WaitGroup
	for i := range 20 {
		wg.Go(func() {
			if _, err := Update(dir, func(l *Ledger) { l.Add(job(string(rune('a'+i)), time.Minute)) }); err != nil {
				t.Error(err)
			}
		})
	}
	wg.Wait()
	l, err := Load(dir)
	if err != nil || len(l.Jobs) != 20 {
		t.Fatalf("got %d jobs, %v", len(l.Jobs), err)
	}
	if err := Remove(dir); err != nil {
		t.Fatal(err)
	}
	if left, _ := os.ReadDir(dir); len(left) != 0 {
		t.Fatalf("left %v", left)
	}
}

func TestDamagedHistoryIsKept(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, fileName)
	if err := os.WriteFile(path, []byte("{oops"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := Update(dir, func(l *Ledger) { l.Add(job("a", time.Minute)) }); err == nil {
		t.Fatal("expected an error")
	}
	if data, _ := os.ReadFile(path); string(data) != "{oops" {
		t.Fatalf("overwrote it with %s", data)
	}
}
