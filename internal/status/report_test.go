package status

import (
	"context"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"maps"
	"math"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	collector_ "go.opentelemetry.io/proto/slim/otlp/collector/metrics/v1"
	metrics "go.opentelemetry.io/proto/slim/otlp/metrics/v1"
	"google.golang.org/protobuf/proto"

	"github.com/calinbogdan/runintosh/internal/runner"
)

type received struct {
	*http.Request
	body *collector_.ExportMetricsServiceRequest
}

func service(t *testing.T, answer func()) (*httptest.Server, chan received) {
	t.Helper()
	got := make(chan received, 100)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		data, _ := io.ReadAll(r.Body)
		body := &collector_.ExportMetricsServiceRequest{}
		if err := proto.Unmarshal(data, body); err != nil {
			t.Errorf("not protobuf: %v", err)
		}
		got <- received{r, body}
		if answer != nil {
			answer()
		}
	}))
	t.Cleanup(srv.Close)
	return srv, got
}

// reporting starts a reporter whose clock moves 10 seconds at each sample, and
// whose Mac is busy a quarter of the time. stop returns why it ended.
func reporting(t *testing.T, endpoint string, headers map[string]string, with ...func(*collector)) (tick func(), stop func() error) {
	t.Helper()
	c, _ := setUp(t, func(string) string { return "" })
	return start(t, c, endpoint, headers, with...)
}

func start(t *testing.T, c *collector, endpoint string, headers map[string]string, with ...func(*collector)) (tick func(), stop func() error) {
	t.Helper()
	// The reporter reads the clock as it starts, so the first sample is at +10s.
	at, ticks := now.Add(-10*time.Second), [4]uint32{}
	c.now = func() time.Time { at = at.Add(10 * time.Second); return at }
	c.cpuTicks = func() ([4]uint32, bool) {
		ticks[0] += 20 // user
		ticks[1] += 4  // system
		ticks[2] += 75 // idle
		ticks[3] += 1  // nice
		return ticks, true
	}
	for _, f := range with {
		f(c)
	}
	exp, err := newExporter(context.Background(), endpoint, headers)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	every, done := make(chan time.Time), make(chan struct{})
	var ended error
	go func() {
		ended = c.report(ctx, every, exp, identity(context.Background(), c.dataDir, "v1.2.3", "mini"))
		close(done)
	}()
	stop = func() error {
		cancel()
		select {
		case <-done:
		case <-time.After(10 * time.Second):
			t.Error("the reporter didn't stop")
			return nil
		}
		return ended
	}
	t.Cleanup(func() { _ = stop() })
	return func() {
		t.Helper()
		select {
		case every <- time.Time{}:
		case <-time.After(5 * time.Second):
			t.Fatal("sampling was delayed")
		}
	}, stop
}

func next(t *testing.T, got chan received) received {
	t.Helper()
	select {
	case r := <-got:
		return r
	case <-time.After(5 * time.Second):
		t.Fatal("nothing was sent")
		return received{}
	}
}

// points returns each metric's data points, and fails on anything but gauges.
func points(t *testing.T, r received) map[string][]*metrics.NumberDataPoint {
	t.Helper()
	out := map[string][]*metrics.NumberDataPoint{}
	for _, m := range r.body.ResourceMetrics[0].ScopeMetrics[0].Metrics {
		g := m.GetGauge()
		if g == nil {
			t.Errorf("%s is not a gauge", m.Name)
			continue
		}
		out[m.Name] = g.DataPoints
	}
	return out
}

func TestReportSendsAMinuteOfSamples(t *testing.T) {
	srv, got := service(t, nil)
	tick, _ := reporting(t, srv.URL+"/custom/path?team=a", map[string]string{"dd-api-key": "k"})
	for range 6 {
		tick()
	}
	r := next(t, got)
	if r.URL.String() != "/custom/path?team=a" || r.Header.Get("dd-api-key") != "k" || r.Header.Get("Content-Type") != "application/x-protobuf" {
		t.Fatalf("sent to %s with %v", r.URL, r.Header)
	}
	all := points(t, r)
	for _, name := range []string{"runintosh.mac.cpu.utilization", "runintosh.mac.memory.usage", "runintosh.mac.memory.limit", "runintosh.mac.disk.free"} {
		p := all[name]
		if len(p) != 6 {
			t.Fatalf("%s has %d samples", name, len(p))
		}
		for i, s := range p {
			if want := now.Add(time.Duration(i+1) * 10 * time.Second); s.TimeUnixNano != uint64(want.UnixNano()) {
				t.Errorf("%s sample %d is at %v", name, i, time.Unix(0, int64(s.TimeUnixNano)).UTC())
			}
		}
	}
	if cpu := all["runintosh.mac.cpu.utilization"][0].GetAsDouble(); cpu != 0.25 {
		t.Errorf("cpu is %v", cpu)
	}
	if all["runintosh.mac.memory.limit"][0].GetAsInt() <= 0 {
		t.Error("no memory limit")
	}
	attrs := map[string]string{}
	for _, a := range r.body.ResourceMetrics[0].Resource.Attributes {
		attrs[a.Key] = a.Value.GetStringValue()
	}
	if attrs["service.name"] != "runintosh" || attrs["service.version"] != "v1.2.3" || attrs["host.name"] != "mini" || len(attrs["host.id"]) != 32 || len(attrs) != 4 {
		t.Errorf("resource is %v", attrs)
	}
}

func TestHostIDSurvivesRestarts(t *testing.T) {
	dir := t.TempDir()
	id := func() string {
		r := identity(context.Background(), dir, "v1", "mini")
		v, _ := r.Set().Value("host.id")
		return v.AsString()
	}
	first := id()
	if first == "" || id() != first {
		t.Fatalf("got %q then %q", first, id())
	}
	if err := Forget(dir); err != nil || id() == first {
		t.Fatalf("the ID was kept: %v", err)
	}
}

// Stray OTEL_* variables must not redirect or change anything.
func TestReportIgnoresOTelVariables(t *testing.T) {
	srv, got := service(t, nil)
	tls := httptest.NewTLSServer(nil)
	t.Cleanup(tls.Close)
	cert := filepath.Join(t.TempDir(), "ca.pem")
	if err := os.WriteFile(cert, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: tls.Certificate().Raw}), 0o600); err != nil {
		t.Fatal(err)
	}
	for name, value := range map[string]string{
		"ENDPOINT": "http://127.0.0.1:1", "METRICS_ENDPOINT": "http://127.0.0.1:1/x",
		"HEADERS": "stray=1", "METRICS_HEADERS": "stray=2", "CERTIFICATE": cert,
		"COMPRESSION": "gzip", "TIMEOUT": "1", "INSECURE": "false",
	} {
		t.Setenv("OTEL_EXPORTER_OTLP_"+name, value)
	}
	tick, _ := reporting(t, srv.URL, nil)
	for range 6 {
		tick()
	}
	r := next(t, got)
	if r.URL.Path != "/" || r.Header.Get("stray") != "" || r.Header.Get("Content-Encoding") != "" {
		t.Fatalf("sent to %s with %v", r.URL, r.Header)
	}
}

func TestSlowServiceNeverDelaysSampling(t *testing.T) {
	release := make(chan struct{})
	srv, got := service(t, func() { <-release })
	tick, stop := reporting(t, srv.URL, nil)
	for range 60 {
		tick()
	}
	next(t, got)
	close(release)
	stop()
	// One was in flight and at most one waited; the others were dropped.
	if len(got) > 2 {
		t.Fatalf("%d more requests", len(got))
	}
}

func TestRefusedReadingsAreDropped(t *testing.T) {
	var refuse http.HandlerFunc
	got := make(chan int, 10)
	refuse = func(w http.ResponseWriter, r *http.Request) {
		got <- 1
		w.WriteHeader(http.StatusUnauthorized)
	}
	srv := httptest.NewServer(refuse)
	t.Cleanup(srv.Close)
	tick, stop := reporting(t, srv.URL, nil)
	for range 12 {
		tick()
	}
	stop()
	if len(got) > 2 {
		t.Fatalf("%d requests for 2 batches", len(got))
	}
}

func TestStoppingSendsWhatIsLeft(t *testing.T) {
	srv, got := service(t, nil)
	tick, stop := reporting(t, srv.URL, nil)
	tick()
	tick()
	tick() // the third is accepted only once the second has been taken
	stop()
	if n := len(points(t, next(t, got))["runintosh.mac.cpu.utilization"]); n != 3 {
		t.Fatalf("%d samples", n)
	}
}

func TestStoppingDoesNotWaitForADeadService(t *testing.T) {
	hang := make(chan struct{})
	srv, _ := service(t, func() { <-hang })
	t.Cleanup(func() { close(hang) })
	tick, stop := reporting(t, srv.URL, nil)
	tick()
	began := time.Now()
	stop()
	if waited := time.Since(began); waited > 8*time.Second {
		t.Fatalf("waited %v", waited)
	}
}

// minute runs six samples of c and returns each series' value by sample, 1 to 6.
// A series is its metric and, for one runner's, the runner.
func minute(t *testing.T, c *collector) map[string]map[int]float64 {
	t.Helper()
	srv, got := service(t, nil)
	tick, _ := start(t, c, srv.URL, nil)
	for range 6 {
		tick()
	}
	out := map[string]map[int]float64{}
	for name, all := range points(t, next(t, got)) {
		for _, p := range all {
			attrs := map[string]string{}
			for _, a := range p.Attributes {
				attrs[a.Key] = a.Value.GetStringValue()
			}
			key := strings.TrimPrefix(name, "runintosh.")
			if runner := attrs["runner"]; runner != "" {
				if attrs["repository"] != "me/app" || len(attrs) != 2 {
					t.Errorf("%s has attributes %v", name, attrs)
				}
				key += " " + runner
			} else if len(attrs) != 0 {
				t.Errorf("%s has attributes %v", name, attrs)
			}
			if out[key] == nil {
				out[key] = map[int]float64{}
			}
			v := p.GetAsDouble()
			if n, ok := p.Value.(*metrics.NumberDataPoint_AsInt); ok {
				v = float64(n.AsInt)
			}
			out[key][int(time.Unix(0, int64(p.TimeUnixNano)).Sub(now)/(10*time.Second))] = v
		}
	}
	return out
}

func check(t *testing.T, got map[string]map[int]float64, series string, want map[int]float64) {
	t.Helper()
	if !maps.EqualFunc(got[series], want, func(a, b float64) bool { return math.Abs(a-b) < 1e-9 }) {
		t.Errorf("%s is %v, want %v", series, got[series], want)
	}
}

func line(pid, parent, group int, age string, seconds float64, kb int, command string) string {
	return fmt.Sprintf("%d %d %d %s %d:%05.2f 0.0 %d %s\n", pid, parent, group, age, int(seconds)/60, math.Mod(seconds, 60), kb, command)
}

func addRunner(t *testing.T, c *collector, n int, name string) string {
	t.Helper()
	dir := runner.Dir(c.dataDir, n)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	settings := `{"agentId":8,"agentName":"` + name + `","gitHubUrl":"https://github.com/me/app"}`
	if err := os.WriteFile(filepath.Join(dir, ".runner"), []byte(settings), 0o600); err != nil {
		t.Fatal(err)
	}
	return dir
}

func six(v float64) map[int]float64   { return map[int]float64{1: v, 2: v, 3: v, 4: v, 5: v, 6: v} }
func after(v float64) map[int]float64 { return map[int]float64{2: v, 3: v, 4: v, 5: v, 6: v} }

func TestReportsABusyAndAnIdleRunner(t *testing.T) {
	c, _ := setUp(t, nil)
	dir, second := runner.Dir(c.dataDir, 1), addRunner(t, c, 2, "mini-2")
	n := 0.0
	c.processes = func(context.Context) ([]process, error) {
		n++
		return parseProcesses(line(1, 0, 1, "2-01:00:00", n, 1024, "/sbin/launchd") +
			line(50, 1, 50, "01:05:00", 0, 1024, "/bin/bash "+dir+"/runsvc.sh") +
			line(51, 50, 50, "01:05:00", 100+n, 1024, dir+"/bin/Runner.Listener run --startuptype service") +
			line(60, 51, 50, "04:00", 20*n, 102400, dir+"/bin.2.339.0/Runner.Worker spawnclient 1 2") +
			line(61, 60, 61, "03:00", 30*n, 204800, "node build.js") +
			line(62, 1, 50, "02:00", 5*n, 102400, "left in the background") +
			line(70, 1, 70, "02:00", 99*n, 102400, "someone else's") +
			line(80, 1, 80, "01:00:00", 7, 1024, "/bin/zsh") +
			line(81, 80, 81, "01:00:00", 2*n, 2048, second+"/bin/Runner.Listener run")), nil
	}
	got := minute(t, c)
	check(t, got, "runner.up mini", six(1))
	check(t, got, "runner.up mini-2", six(1))
	// The first sample has nothing to compare with.
	check(t, got, "runner.cpu.utilization mini", after(0.56))
	check(t, got, "runner.cpu.utilization mini-2", after(0.02))
	check(t, got, "runners.cpu.utilization", after(0.58))
	check(t, got, "runner.memory.usage mini", six(402<<20))
	check(t, got, "runner.memory.usage mini-2", six(2<<20))
	check(t, got, "runners.memory.usage", six(404<<20))
	check(t, got, "jobs.running", six(1))
	check(t, got, "jobs.limit", six(2))
}

func TestReportsAChangingRunner(t *testing.T) {
	c, _ := setUp(t, nil)
	dir := runner.Dir(c.dataDir, 1)
	listener := func(pid int, age string, seconds float64) string {
		return line(pid, 1, pid, age, seconds, 1024, dir+"/bin/Runner.Listener run")
	}
	child := func(pid int, age string, seconds float64) string {
		return line(pid, 51, 51, age, seconds, 1024, "node")
	}
	n := 0
	c.processes = func(ctx context.Context) ([]process, error) {
		if _, ok := ctx.Deadline(); !ok {
			t.Error("a hung ps would stop all readings")
		}
		n++
		var out string
		switch n {
		case 1:
			out = listener(51, "01:00", 1) + child(61, "01:00", 50)
		case 2: // 61 is now another process, and 63 is new
			out = listener(51, "01:10", 2) + child(61, "00:04", 3) + child(63, "00:05", 2)
		case 3: // the runner has just stopped
		case 4:
			return nil, errors.New("ps failed")
		case 5: // setup adds a runner; 99 is old but was never seen, so its use is unknown
			out = listener(90, "00:03", 0.5) + line(99, 90, 90, "01:00", 40, 1024, "node")
			addRunner(t, c, 2, "mini-2")
		case 6:
			second := runner.Dir(c.dataDir, 2)
			out = listener(90, "00:13", 1.5) + line(91, 1, 91, "00:02", 1, 1024, second+"/bin/Runner.Listener run")
		}
		return parseProcesses(out), nil
	}
	got := minute(t, c)
	check(t, got, "runner.up mini", map[int]float64{1: 1, 2: 1, 3: 0, 5: 1, 6: 1})
	check(t, got, "runner.up mini-2", map[int]float64{6: 1})
	check(t, got, "runner.cpu.utilization mini", map[int]float64{2: 0.06, 5: 0.0025, 6: 0.01})
	check(t, got, "runner.cpu.utilization mini-2", map[int]float64{6: 0.01})
	check(t, got, "runners.cpu.utilization", map[int]float64{2: 0.06, 3: 0, 5: 0.0025, 6: 0.02})
	check(t, got, "runner.memory.usage mini", map[int]float64{1: 2 << 20, 2: 3 << 20, 5: 2 << 20, 6: 1 << 20})
	check(t, got, "runners.memory.usage", map[int]float64{1: 2 << 20, 2: 3 << 20, 3: 0, 5: 2 << 20, 6: 2 << 20})
	check(t, got, "jobs.running", map[int]float64{1: 0, 2: 0, 3: 0, 5: 0, 6: 0})
	check(t, got, "jobs.limit", map[int]float64{1: 1, 2: 1, 3: 1, 4: 1, 5: 1, 6: 2})
	if len(got["mac.cpu.utilization"]) != 6 || len(got["mac.memory.usage"]) != 6 {
		t.Errorf("a failed ps cost the Mac's readings: %v", got)
	}
}

func TestReportsAMacWithNoRunner(t *testing.T) {
	c, write := setUp(t, func(string) string { return "" })
	write("_diag/Runner_20261224-090000-utc.log", listenerStart)
	got := minute(t, c)
	if _, err := os.Stat(filepath.Join(c.dataDir, "history.json")); !os.IsNotExist(err) {
		t.Errorf("the reporter wrote the job history: %v", err)
	}
	check(t, got, "jobs.limit", six(1))
	if err := os.Remove(filepath.Join(runner.Dir(c.dataDir, 1), ".runner")); err != nil {
		t.Fatal(err)
	}
	got = minute(t, c)
	check(t, got, "jobs.limit", six(0))
	check(t, got, "jobs.running", six(0))
	if len(got["mac.cpu.utilization"]) != 6 {
		t.Errorf("no Mac readings: %v", got)
	}
}

// ps counts a process's age in whole seconds, rounded down, so one that looks
// younger than the interval may have been there at the previous sample.
func TestAProcessSeenBeforeIsNotCountedTwice(t *testing.T) {
	for name, c2 := range map[string]struct {
		age           string
		seconds, want float64
	}{
		"the same process":   {"00:10", 101, 1},
		"its ID was reused":  {"00:10", 3, 3},
		"surely a later one": {"00:08", 101, 101},
	} {
		t.Run(name, func(t *testing.T) {
			c, _ := setUp(t, nil)
			dir := runner.Dir(c.dataDir, 1)
			ps := line(51, 1, 51, "01:00", 100, 1024, dir+"/bin/Runner.Listener run")
			c.processes = func(context.Context) ([]process, error) { return parseProcesses(ps), nil }
			c.cores = 1000 // so that nothing reaches the cap
			c.sample(context.Background())
			c.now = func() time.Time { return now.Add(10500 * time.Millisecond) }
			ps = line(51, 1, 51, c2.age, c2.seconds, 1024, dir+"/bin/Runner.Listener run")
			got := c.sample(context.Background()).load.runners[0].cpu
			if want := c2.want / 10.5 / 1000; math.Abs(got-want) > 1e-9 {
				t.Errorf("cpu is %v, want %v", got, want)
			}
		})
	}
}
