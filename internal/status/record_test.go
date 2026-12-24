package status

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/calinbogdan/runintosh/internal/ledger"
)

// finishedJob returns the logs of a job that ran for 2 minutes from the hour.
func finishedJob(day, name, file, key string) (listener, workerFile, worker string) {
	listener = fmt.Sprintf("[x] WRITE LINE: 2026-12-%s 08:00:00Z: Running job: %s\n[x] WRITE LINE: 2026-12-%s 08:02:00Z: Job %s completed with result: Succeeded\n", day, name, day, name)
	worker = strings.NewReplacer("Build and test", name, `"contextData": {`, `"variables": {
    "system.github.job": {
      "value": "`+key+`"
    }
  },
  "contextData": {`, `"k": "repository",`, `"k": "workflow_ref",
          "v": "me/app/.github/workflows/`+file+`@refs/heads/main"
        },
        {
          "k": "repository",`).Replace(jobMessage)
	return listener, "_diag/Worker_202612" + day + "-080001-utc.log", worker
}

func TestRecordReadsEveryLogOnce(t *testing.T) {
	c, write := setUp(t, func(string) string { return "" })
	for i, day := range []string{"01", "02", "03", "04", "05"} {
		l, file, w := finishedJob(day, fmt.Sprintf("test (%d)", i), "ci.yml", "test")
		write("_diag/Runner_202612"+day+"-000000-utc.log", l)
		if i > 0 { // the first one's details are gone
			write(file, w)
		}
	}
	if _, err := ledger.Update(c.dataDir, func(l *ledger.Ledger) {
		l.Learn([]ledger.Before{{Workflow: "ci.yml", Name: "test (4)", Label: "ubuntu-latest", Median: 5 * time.Minute, Runs: 4}},
			[]ledger.Moved{{Workflow: "ci.yml", ID: "test", Label: "macos-15"}})
	}); err != nil {
		t.Fatal(err)
	}

	got := view(take(t, c))
	// 4 jobs of 2 minutes on a Mac, and one of 5 on Linux.
	for _, want := range []string{"$0.53 this month   $0.53 all time   (estimates)", "Running time                3m 0s less than on GitHub this month"} {
		if !strings.Contains(got, want) {
			t.Errorf("missing %q in:\n%s", want, got)
		}
	}
	l, err := Record(c.dataDir)
	if err != nil || len(l.Jobs) != 5 {
		t.Fatalf("got %d jobs, %v", len(l.Jobs), err)
	}
	if j := l.Jobs[0]; j.Workflow != "" || !j.Guessed {
		t.Errorf("got %+v, want a guess", j)
	}
	if j := l.Jobs[1]; j.Workflow != "ci.yml" || j.ID != "test" || j.Guessed {
		t.Errorf("got %+v", j)
	}

	// A job that finishes while status is open.
	line, file, w := finishedJob("06", "test (4)", "ci.yml", "test")
	write(file, w)
	write("_diag/Runner_20261205-000000-utc.log", line)
	if s := take(t, c); s.Savings.Month != 4*2*62+2*5*6 || s.Savings.Compared != 2 {
		t.Errorf("after refresh: %+v", s.Savings)
	}
}

func TestSavingsSaysWhenTheMacIsSlower(t *testing.T) {
	got := strings.Join(savings(&ledger.Summary{Faster: -90 * time.Second, Compared: 1}), "\n")
	if !strings.Contains(got, "1m 30s slower than on GitHub") || strings.Contains(got, "estimate") {
		t.Errorf("got %q", got)
	}
	if got := savings(nil); !strings.Contains(got[0], "unknown") {
		t.Errorf("got %q", got)
	}
}
