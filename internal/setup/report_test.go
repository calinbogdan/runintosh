package setup

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/calinbogdan/runintosh/internal/config"
)

// metricsService answers every reading with status, and returns its URL, which
// holds a key, and what it was sent.
func metricsService(t *testing.T, status int) (endpoint string, requests *atomic.Int32) {
	t.Helper()
	requests = &atomic.Int32{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		w.WriteHeader(status)
		_ = r.Header.Write(w)
	}))
	t.Cleanup(srv.Close)
	return srv.URL + "/v1/metrics", requests
}

func withMetrics(t *testing.T, f fixture, on bool) {
	t.Helper()
	url, _ := metricsService(t, http.StatusOK)
	sendingTo(t, f, url, on)
}

func sendingTo(t *testing.T, f fixture, endpoint string, on bool) {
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
	if f.mac.reporting != f.path || !strings.Contains(f.output(), "send how busy this Mac and its runners are, and its free disk space, to http://127.0.0.1") || strings.Contains(f.output(), "s3cret") {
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

func TestSetupSendsATestReading(t *testing.T) {
	f := start(t, direct("me/app", config.StartManual), map[string]any{"Choose workflow": false})
	url, requests := metricsService(t, http.StatusOK)
	sendingTo(t, f, url+"?key=s3cret", true)
	f.run(f.setup, "--config", f.path)
	out := f.output()
	for _, want := range []string{"Sending metrics to " + url, "Sent a test reading", "runintosh.mac.memory.limit", "host.name", "doesn't prove", filepath.Join(f.dataDir, "metrics.log")} {
		if !strings.Contains(out, want) {
			t.Errorf("no %q in:\n%s", want, out)
		}
	}
	if requests.Load() != 1 || strings.Contains(out, "s3cret") {
		t.Fatalf("%d requests:\n%s", requests.Load(), out)
	}
}

func TestAFailedTestReadingIsOnlyAWarning(t *testing.T) {
	f := start(t, direct("me/app", config.StartManual), map[string]any{"Choose workflow": false})
	url, _ := metricsService(t, http.StatusUnauthorized)
	sendingTo(t, f, url+"?key=s3cret", true)
	f.run(f.setup, "--config", f.path)
	out := f.output()
	if !strings.Contains(out, "the test reading failed: the service answered 401 Unauthorized") || strings.Contains(out, "s3cret") {
		t.Fatal(out)
	}
	if f.installed() == nil || f.mac.reporting != f.path || !strings.Contains(out, "runintosh start") {
		t.Fatalf("not set up:\n%s", out)
	}
}

func TestAFailedReporterDoesNotStopSetup(t *testing.T) {
	f := start(t, direct("me/app", config.StartManual), nil)
	withMetrics(t, f, true)
	f.mac.reportErr = errors.New("launchd said no")
	f.run(f.setup, "--config", f.path)
	// The workflows are still offered, after the warning.
	if out := f.output(); !strings.Contains(out, "launchd said no") || !strings.Contains(out, "runintosh start") || !slices.ContainsFunc(f.ask.asked, func(q string) bool { return strings.HasPrefix(q, "Choose workflow") }) {
		t.Fatal(out)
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
	// The reporter makes these as it runs.
	for _, name := range []string{"host-id", "metrics.log"} {
		if err := os.WriteFile(filepath.Join(f.dataDir, name), []byte("abc\n"), 0o600); err != nil {
			t.Fatal(err)
		}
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
	// Restarted after a failure or an update, but not once metrics are off.
	out, err := exec.Command("/usr/bin/plutil", "-extract", "KeepAlive", "json", "-o", "-", path).Output()
	if err != nil || string(out) != `{"SuccessfulExit":false}` {
		t.Errorf("KeepAlive is %s, %v", out, err)
	}
}

func TestTelemetryAppliesOnlyMetrics(t *testing.T) {
	f := start(t, direct("me/app", config.StartManual), map[string]any{"Choose workflow": false})
	url, requests := metricsService(t, http.StatusOK)
	sendingTo(t, f, url, true)
	telemetry := func() {
		t.Helper()
		if err := f.telemetry(f.path); err != nil {
			t.Fatal(err)
		}
	}
	telemetry()
	if f.mac.reporting != "" || requests.Load() != 0 || !strings.Contains(f.output(), "no runner yet") {
		t.Fatalf("without a runner:\n%s", f.output())
	}

	sendingTo(t, f, url, false)
	f.run(f.setup, "--config", f.path)
	asked := len(f.ask.asked)
	sendingTo(t, f, url, true)
	telemetry()
	if f.mac.reporting != f.path || requests.Load() != 1 || len(f.ask.asked) != asked {
		t.Fatalf("reporting %q, %d requests:\n%s", f.mac.reporting, requests.Load(), f.output())
	}
	sendingTo(t, f, url, false)
	telemetry()
	if f.mac.reporting != "" || f.installed() == nil {
		t.Fatalf("reporting %q:\n%s", f.mac.reporting, f.output())
	}
}
