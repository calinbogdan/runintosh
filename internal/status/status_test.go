package status

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

var now = time.Date(2026, 12, 24, 10, 5, 0, 0, time.UTC)

const jobMessage = `[2026-12-24 10:01:00Z INFO Worker] Job message:
 {
  "messageType": "PipelineAgentJobRequest",
  "jobDisplayName": "Build and test",
  "contextData": {
    "github": {
      "t": 2,
      "d": [
        {
          "k": "repository",
          "v": "me/app"
        },
        {
          "k": "event",
          "v": {
            "t": 2,
            "d": [
              {
                "k": "workflow",
                "v": "not this one"
              }
            ]
          }
        },
        {
          "k": "workflow",
          "v": "CI"
        },
        {
          "k": "ref_name",
          "v": "12/merge"
        },
        {
          "k": "head_ref",
          "v": "fix-login"
        }
      ]
    }
  }
}
[2026-12-24 10:01:00Z INFO JobRunner] Job ID 1
`

const listenerStart = `[2026-12-24 09:00:00Z INFO Terminal] WRITE LINE: 2026-12-24 09:00:00Z: Listening for Jobs
[2026-12-24 09:10:00Z INFO Terminal] WRITE LINE: 2026-12-24 09:10:00Z: Running job: Lint
[2026-12-24 09:11:03Z INFO Terminal] WRITE LINE: 2026-12-24 09:11:03Z: Job Lint completed with result: Failed
[2026-12-24 10:00:59Z INFO Terminal] WRITE LINE: 2026-12-24 10:00:59Z: Running job: Build and test
`

// setUp returns a collector for one runner and a function that appends to its logs.
func setUp(t *testing.T, ps func(dir string) string) (*collector, func(file, text string)) {
	t.Helper()
	data := t.TempDir()
	dir := filepath.Join(data, "runner")
	if err := os.MkdirAll(filepath.Join(dir, "_diag"), 0o700); err != nil {
		t.Fatal(err)
	}
	write := func(file, text string) {
		t.Helper()
		f, err := os.OpenFile(filepath.Join(dir, file), os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
		if err != nil {
			t.Fatal(err)
		}
		defer f.Close()
		if _, err := f.WriteString(text); err != nil {
			t.Fatal(err)
		}
	}
	write(".runner", `{"agentId":7,"agentName":"mini","gitHubUrl":"https://github.com/me/app"}`)
	c := newCollector(data)
	c.cores = 10
	c.now = func() time.Time { return now }
	c.processes = func(context.Context) ([]process, error) { return parseProcesses(ps(dir)), nil }
	return c, write
}

func take(t *testing.T, c *collector) Snapshot {
	t.Helper()
	s, err := c.snapshot(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func busyMac(dir string) string {
	return `
    1     0     1 2-01:00:00 0:00.00   0.0   1024 /sbin/launchd
   50     1    50    01:05:00 0:00.00   0.0   1024 /bin/bash ` + dir + `/runsvc.sh
   51    50    50    01:05:00 0:00.00   1.0   1024 ` + dir + `/bin/Runner.Listener run --startuptype service
   60    51    50       04:00 0:00.00  10.0 102400 ` + dir + `/bin.2.339.0/Runner.Worker spawnclient 1 2
   61    60    50       03:00 0:00.00 200.0 204800 node build.js
   62     1    50       02:00 0:00.00  40.0 102400 left in the background
   70     1    70       02:00 0:00.00  99.0 102400 someone else's
`
}

func TestRunningJob(t *testing.T) {
	c, write := setUp(t, busyMac)
	write("_diag/Runner_20261224-090000-utc.log", listenerStart)
	write("_diag/Worker_20261224-091000-utc.log", strings.ReplaceAll(jobMessage, "Build and test", "Lint"))
	write("_diag/Worker_20261224-100100-utc.log", jobMessage+
		"[2026-12-24 10:01:05Z INFO StepsRunner] Processing step: DisplayName='Say 'hi''\n"+
		"[2026-12-24 10:01:06Z INFO CompositeActionHandler] Processing embedded step: DisplayName='inner'\n"+
		"[2026-12-24 10:01:07Z INFO StepsRunner] Processing step: Displ")

	s := take(t, c)
	r := s.Runners[0]
	if r.State != busy || r.Job == nil {
		t.Fatalf("got %+v, want a busy runner", r)
	}
	want := Job{Name: "Build and test", Repo: "me/app", Workflow: "CI", Branch: "fix-login", Step: "Say 'hi'",
		Started: now.Add(-4 * time.Minute), CPU: 25, Memory: 400 << 20}
	if *r.Job != want {
		t.Errorf("got  %+v\nwant %+v", *r.Job, want)
	}
	if len(s.Finished) != 1 || s.Finished[0].Name != "Lint" || s.Finished[0].Result != "Failed" ||
		s.Finished[0].Ended.Sub(s.Finished[0].Started) != 63*time.Second {
		t.Errorf("finished: %+v", s.Finished)
	}

	// The unfinished line is completed, and the log moves on to a second file.
	write("_diag/Worker_20261224-100100-utc.log", "ayName='npm ci'\n")
	if got := take(t, c).Runners[0].Job.Step; got != "npm ci" {
		t.Errorf("step after refresh: %q", got)
	}
	write("_diag/Worker_20261224-100400-utc.log", "[2026-12-24 10:04:00Z INFO StepsRunner] Processing step: DisplayName='npm test'\n")
	if got := take(t, c).Runners[0].Job; got.Step != "npm test" || got.Name != "Build and test" {
		t.Errorf("after the log moved on: %+v", got)
	}
}

func TestUnreadableLogs(t *testing.T) {
	c, write := setUp(t, busyMac)
	write("_diag/Runner_20261224-090000-utc.log", listenerStart)
	// A masked secret can break the JSON.
	write("_diag/Worker_20261224-100100-utc.log", strings.Replace(jobMessage, `"t": 2`, `"t": ***`, 1))
	s := take(t, c)
	job := s.Runners[0].Job
	if job.Name != "Build and test" || job.Repo != "me/app" || job.Workflow != "" || job.Memory == 0 {
		t.Errorf("got %+v", job)
	}
	if !strings.Contains(view(s), "Workflow  unknown") {
		t.Errorf("missing details should show as unknown:\n%s", view(s))
	}
}

func TestIdleStoppedAndMissing(t *testing.T) {
	ps := func(dir string) string {
		return "51 1 50 01:00 0:00.00 0.0 1024 " + dir + "/bin/Runner.Listener run\n"
	}
	c, _ := setUp(t, func(dir string) string { return ps(dir) })
	if r := take(t, c).Runners[0]; r.State != idle || r.Job != nil {
		t.Errorf("got %+v, want idle", r)
	}
	// Another runner's folder can start with the same name.
	ps = func(dir string) string {
		return "51 1 50 01:00 0:00.00 0.0 1024 " + dir + "-2/bin/Runner.Listener run\n"
	}
	if r := take(t, c).Runners[0]; r.State != stopped {
		t.Errorf("got %+v, want stopped", r)
	}
	if _, err := newCollector(t.TempDir()).snapshot(context.Background()); err == nil || !strings.Contains(err.Error(), "runintosh init") {
		t.Errorf("no runner: %v", err)
	}
}

func TestKeepsNewestFinished(t *testing.T) {
	c, write := setUp(t, func(string) string { return "" })
	job := func(day, name string) string {
		return "[x] WRITE LINE: 2026-12-" + day + " 08:00:00Z: Running job: " + name + "\n" +
			"[x] WRITE LINE: 2026-12-" + day + " 08:01:00Z: Job " + name + " completed with result: Succeeded\n"
	}
	write("_diag/Runner_20261201-000000-utc.log", job("01", "a")+job("02", "b"))
	write("_diag/Runner_20261203-000000-utc.log", job("03", "c")+job("04", "d"))
	names := func() (s string) {
		for _, f := range take(t, c).Finished {
			s += f.Name
		}
		return s
	}
	if got := names(); got != "dcb" {
		t.Errorf("got %q, want dcb", got)
	}
	write("_diag/Runner_20261203-000000-utc.log", job("05", "e"))
	if got := names(); got != "edc" {
		t.Errorf("after refresh: got %q, want edc", got)
	}
}

func TestViewIsSafeToPrint(t *testing.T) {
	s := Snapshot{At: now, Runners: []Runner{{Name: "mini", State: busy, Job: &Job{Name: "a\x1b]0;evil\x07\nb"}}}}
	if got := view(s); strings.ContainsAny(got, "\x1b\x07") || !strings.Contains(got, "a]0;evilb") {
		t.Errorf("got %q", got)
	}
}

func TestParseMemoryUsed(t *testing.T) {
	const out = `Mach Virtual Memory Statistics: (page size of 16384 bytes)
Pages free:                                    23577.
Pages wired down:                                 10.
Pages purgeable:                                   1.
"Translation faults":                    16396821925.
Anonymous pages:                                  20.
Pages occupied by compressor:                      5.
`
	if got := parseMemoryUsed(out); got != 34*16384 {
		t.Errorf("got %d", got)
	}
	if got := parseMemoryUsed("something else"); got != unknown {
		t.Errorf("unreadable: got %d", got)
	}
}

func TestParseAge(t *testing.T) {
	for in, want := range map[string]time.Duration{
		"00:07": 7 * time.Second, "01:02:03": time.Hour + 2*time.Minute + 3*time.Second, "2-00:00:01": 48*time.Hour + time.Second,
	} {
		if got := parseAge(in); got != want {
			t.Errorf("%s: got %s, want %s", in, got, want)
		}
	}
}
