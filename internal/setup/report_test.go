package setup

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/calinbogdan/runintosh/internal/config"
)

const endpoint = "https://example.com/v1/metrics"

func withMetrics(t *testing.T, f fixture, on bool) {
	t.Helper()
	cfg := direct("me/app", config.StartManual)
	headers := ""
	if on {
		cfg.Metrics, headers = &config.Metrics{Endpoint: endpoint}, "dd-api-key=s3cret"
	}
	if err := config.SaveHeaders(f.path, headers); err != nil {
		t.Fatal(err)
	}
	if err := config.Save(f.path, *cfg); err != nil {
		t.Fatal(err)
	}
}

func TestSetupTurnsTheReporterOnAndOff(t *testing.T) {
	f := start(t, direct("me/app", config.StartManual), map[string]any{"Choose workflow": false})
	withMetrics(t, f, true)
	f.run(f.setup, "--config", f.path)
	// Even though the runner is started by hand.
	if f.mac.reporting != f.path || !strings.Contains(f.output(), "send how busy this Mac and its runners are, and its free disk space, to "+endpoint) || strings.Contains(f.output(), "s3cret") {
		t.Fatalf("reporting %q:\n%s", f.mac.reporting, f.output())
	}
	f.run(f.setup, "--config", f.path)
	if f.mac.reports != 2 {
		t.Fatalf("started %d times", f.mac.reports)
	}
	// Off, with a key left behind by editing the config by hand.
	if err := config.Save(f.path, *direct("me/app", config.StartManual)); err != nil {
		t.Fatal(err)
	}
	f.out.(interface{ Reset() }).Reset()
	f.run(f.setup, "--config", f.path)
	if f.mac.reporting != "" || exists(config.HeadersPath(f.path)) || !strings.Contains(f.output(), "stop sending metrics") {
		t.Fatalf("still reporting %q:\n%s", f.mac.reporting, f.output())
	}
}

func TestDecliningStartsNoReporter(t *testing.T) {
	f := start(t, direct("me/app", config.StartManual), map[string]any{"Set up this Mac": false})
	withMetrics(t, f, true)
	f.run(f.setup, "--config", f.path)
	if f.mac.reporting != "" {
		t.Fatal("the reporter was started")
	}
}

func TestResetRemovesEverythingTheReporterHad(t *testing.T) {
	f := start(t, direct("me/app", config.StartManual), map[string]any{"Choose workflow": false})
	f.gh.user = "me"
	withMetrics(t, f, true)
	f.run(f.setup, "--yes", "--config", f.path)
	// The reporter makes this when it first runs.
	if err := os.WriteFile(filepath.Join(f.dataDir, "host-id"), []byte("abc\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	f.run(f.reset, "--yes", "--config", f.path)
	if f.mac.reporting != "" || exists(f.dataDir) || exists(filepath.Dir(f.path)) {
		t.Fatalf("left behind:\n%s", f.output())
	}
}

func TestReportPlistIsValidWithAwkwardPaths(t *testing.T) {
	path := filepath.Join(t.TempDir(), "report.plist")
	plist := reportPlist("/Users/a&b/runintosh", "/Users/a&b/<config>.json", "/Users/a&b/data/runintosh")
	if err := os.WriteFile(path, []byte(plist), 0o600); err != nil {
		t.Fatal(err)
	}
	if out, err := exec.Command("/usr/bin/plutil", "-lint", path).CombinedOutput(); err != nil {
		t.Fatalf("%s", out)
	}
}
