package setup

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/calinbogdan/runintosh/internal/config"
	"github.com/calinbogdan/runintosh/internal/ledger"
	"github.com/calinbogdan/runintosh/internal/runner"
)

func TestMovingJobsSavesHowTheyRanOnGitHub(t *testing.T) {
	f := start(t, direct("me/app", config.StartLogin), nil)
	f.run(f.setup, "--config", f.path)
	l, err := ledger.Load(f.dataDir)
	if err != nil {
		t.Fatal(err)
	}
	// Runs of 1, 2 and 9 minutes; self-hosted, failed and skipped ones don't count.
	want := ledger.Before{Workflow: "ci.yml", Name: "mac", Label: "macos-latest", Median: 2 * time.Minute, Runs: 3}
	if len(l.Before) != 1 || l.Before[0] != want {
		t.Errorf("before: %+v", l.Before)
	}
	if len(l.Moved) != 1 || l.Moved[0] != (ledger.Moved{Workflow: "ci.yml", ID: "mac", Label: "macos-latest"}) {
		t.Errorf("moved: %+v", l.Moved)
	}
	if !f.mac.records {
		t.Error("no login item")
	}
}

const finished = `[x] WRITE LINE: 2026-12-01 08:00:00Z: Running job: mac
[x] WRITE LINE: 2026-12-01 08:03:00Z: Job mac completed with result: Succeeded
`

const message = `[2026-12-01 08:00:01Z INFO Worker] Job message:
 {
  "jobDisplayName": "mac",
  "contextData": {"github": {"d": [{"k": "workflow_ref", "v": "me/app/.github/workflows/ci.yml@refs/heads/main"}]}}
}
`

func (f fixture) log(n int, name, text string) {
	f.t.Helper()
	dir := filepath.Join(runner.Dir(f.dataDir, n), "_diag")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		f.t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, name), []byte(text), 0o600); err != nil {
		f.t.Fatal(err)
	}
}

func TestSetupAgainPricesJobsMovedEarlier(t *testing.T) {
	f := setUp(t, map[string]any{"Choose workflow": false, "Remove the runner": true})
	f.log(1, "Runner_20261201-000000-utc.log", finished)
	f.log(1, "Worker_20261201-080001-utc.log", message)
	f.gh.calls = nil
	f.run(f.setup, "--config", f.path)
	if !f.gh.called("GET repos/me/app/actions/workflows/ci.yml/runs?status=success&per_page=20&created=%3C2026-12-01T08%3A00%3A00Z") {
		t.Errorf("calls: %v", f.gh.calls)
	}
	l, _ := ledger.Load(f.dataDir)
	if len(l.Jobs) != 1 || l.Jobs[0].Guessed || l.Jobs[0].Usual != 2*time.Minute {
		t.Fatalf("got %+v", l.Jobs)
	}

	f.run(f.reset, "--config", f.path)
	if !strings.Contains(f.output(), "about $0.12 on GitHub Actions") || f.mac.records || exists(f.dataDir) {
		t.Errorf("after reset:\n%s", f.output())
	}
}

func TestHistoryOutlivesARemovedRunner(t *testing.T) {
	cfg := direct("me/app", config.StartManual)
	cfg.Runner.Jobs = 2
	f := start(t, cfg, map[string]any{"Choose workflow": false})
	f.run(f.setup, "--config", f.path)
	f.log(2, "Runner_20261201-000000-utc.log", finished)
	cfg.Runner.Jobs = 1
	if err := config.Save(f.path, *cfg); err != nil {
		t.Fatal(err)
	}
	f.run(f.setup, "--config", f.path)
	if l, _ := ledger.Load(f.dataDir); len(l.Jobs) != 1 {
		t.Errorf("got %+v", l.Jobs)
	}
	if f.mac.records {
		t.Error("a runner started by hand shouldn't get a login item")
	}
}

func TestRecordPlist(t *testing.T) {
	path := filepath.Join(t.TempDir(), "a.plist")
	if err := os.WriteFile(path, []byte(recordPlist("/Users/a&b/bin/runintosh", "/Users/a&b/share/runintosh")), 0o600); err != nil {
		t.Fatal(err)
	}
	for key, want := range map[string]string{"ProgramArguments.0": "/Users/a&b/bin/runintosh", "EnvironmentVariables.XDG_DATA_HOME": "/Users/a&b/share"} {
		out, err := exec.Command("/usr/bin/plutil", "-extract", key, "raw", "-o", "-", path).CombinedOutput()
		if err != nil || strings.TrimSpace(string(out)) != want {
			t.Errorf("%s: got %s, %v", key, out, err)
		}
	}
}

func TestStablePathSurvivesHomebrewUpgrades(t *testing.T) {
	brew := t.TempDir()
	program := filepath.Join(brew, "Cellar", "runintosh", "1.0", "bin", "runintosh")
	if got := stablePath(program); got != program {
		t.Errorf("without a link: %s", got)
	}
	link := filepath.Join(brew, "bin", "runintosh")
	if err := os.MkdirAll(filepath.Dir(link), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(link, nil, 0o700); err != nil {
		t.Fatal(err)
	}
	if got := stablePath(program); got != link {
		t.Errorf("got %s", got)
	}
}
