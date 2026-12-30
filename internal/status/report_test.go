package status

import (
	"context"
	"encoding/pem"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"

	collector_ "go.opentelemetry.io/proto/slim/otlp/collector/metrics/v1"
	metrics "go.opentelemetry.io/proto/slim/otlp/metrics/v1"
	"google.golang.org/protobuf/proto"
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
// whose Mac is busy a quarter of the time.
func reporting(t *testing.T, endpoint string, headers map[string]string, with ...func(*collector)) (tick func(), stop func()) {
	t.Helper()
	c, _ := setUp(t, func(string) string { return "" })
	at, ticks := now, [4]uint32{}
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
	go func() {
		c.report(ctx, every, exp, identity(context.Background(), c.dataDir, "v1.2.3", "mini"))
		close(done)
	}()
	stop = func() {
		cancel()
		select {
		case <-done:
		case <-time.After(10 * time.Second):
			t.Error("the reporter didn't stop")
		}
	}
	t.Cleanup(stop)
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
