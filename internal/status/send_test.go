package status

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	collector_ "go.opentelemetry.io/proto/slim/otlp/collector/metrics/v1"
	"google.golang.org/protobuf/proto"

	"github.com/calinbogdan/runintosh/internal/config"
)

// echo answers with the request's headers, as a careless service might.
func echo(status int) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(status)
		_ = r.Header.Write(w)
		_, _ = w.Write([]byte(r.URL.String()))
	}
}

// rejecting accepts the request but not its readings, and quotes the headers.
func rejecting(w http.ResponseWriter, r *http.Request) {
	data, _ := proto.Marshal(&collector_.ExportMetricsServiceResponse{PartialSuccess: &collector_.ExportMetricsPartialSuccess{
		RejectedDataPoints: 3, ErrorMessage: "bad token " + r.Header.Get("dd-api-key"),
	}})
	w.Header().Set("Content-Type", "application/x-protobuf")
	_, _ = w.Write(data)
}

func secretless(t *testing.T, text string) {
	t.Helper()
	if strings.Contains(text, "s3cret") {
		t.Errorf("the key is shown: %s", text)
	}
}

func TestSendTestSaysWhyItFailed(t *testing.T) {
	hang := make(chan struct{})
	for name, c := range map[string]struct {
		answer http.HandlerFunc // nil for a server that is down
		want   string
	}{
		"down":       {nil, "connection refused"},
		"slow":       {func(http.ResponseWriter, *http.Request) { <-hang }, "didn't answer in time"},
		"refusing":   {echo(http.StatusUnauthorized), "401 Unauthorized; check the headers"},
		"wrong path": {echo(http.StatusNotFound), "404 Not Found; check the URL"},
		"busy":       {echo(http.StatusServiceUnavailable), "503 Service Unavailable"},
		"rejecting":  {rejecting, "rejected 3 readings"},
	} {
		t.Run(name, func(t *testing.T) {
			srv := httptest.NewServer(c.answer)
			defer srv.Close()
			if name == "slow" {
				defer close(hang) // before Close, which waits for the handler
			}
			if c.answer == nil {
				srv.Close()
			}
			ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
			defer cancel()
			_, err := SendTest(ctx, srv.URL+"/v1?key=s3cret", map[string]string{"dd-api-key": "s3cret"}, t.TempDir(), "v1")
			if err == nil || !strings.Contains(err.Error(), c.want) {
				t.Fatalf("got %v, want %q", err, c.want)
			}
			secretless(t, err.Error())
		})
	}
}

func TestSendTestSendsOneReading(t *testing.T) {
	srv, got := service(t, nil)
	// setup runs this every time, so no finished job may go with it.
	c, write := setUp(t, nil)
	write(listenerFile, running(-60, "old")+completed(-50, "old", "Succeeded"))
	host, err := SendTest(context.Background(), srv.URL, nil, c.dataDir, "v1.2.3")
	if err != nil || host == "" {
		t.Fatalf("%q, %v", host, err)
	}
	all := points(t, next(t, got))
	if n := len(all["runintosh.mac.memory.limit"]); n != 1 {
		t.Fatalf("%d readings", n)
	}
	for name := range all {
		if !strings.HasPrefix(name, "runintosh.mac.") {
			t.Errorf("sent %s", name)
		}
	}
}

func TestFailuresAreLoggedOnceAndSoIsRecovery(t *testing.T) {
	var requests atomic.Int32
	got := make(chan struct{}, 10)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if requests.Add(1) <= 2 {
			echo(http.StatusForbidden)(w, r)
		}
		got <- struct{}{}
	}))
	t.Cleanup(srv.Close)
	var log string
	tick, stop := reporting(t, srv.URL+"/?key=s3cret", map[string]string{"dd-api-key": "s3cret"}, func(c *collector) { log = LogPath(c.dataDir) })
	for range 4 {
		for range 6 {
			tick()
		}
		<-got
	}
	stop()
	data, err := os.ReadFile(log)
	if err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(strings.TrimSpace(string(data)), "\n")
	if len(lines) != 2 || !strings.Contains(lines[0], "sending failed: the service answered 403 Forbidden") || !strings.Contains(lines[1], "sending works again") {
		t.Fatalf("log:\n%s", data)
	}
	for _, line := range lines {
		at, _, _ := strings.Cut(line, " ")
		if _, err := time.Parse(time.RFC3339, at); err != nil {
			t.Error(err)
		}
	}
	secretless(t, string(data))
}

func TestTheLogStaysSmallAndIsForgotten(t *testing.T) {
	dir := t.TempDir()
	l := newLog(dir)
	for range 2000 {
		l.note(context.DeadlineExceeded)
		l.note(nil)
	}
	info, err := os.Stat(LogPath(dir))
	if err != nil || info.Size() > 64<<10 {
		t.Fatalf("%v, %v", info, err)
	}
	// A restart while still failing is not a new failure.
	l.note(context.DeadlineExceeded)
	before, _ := os.ReadFile(LogPath(dir))
	newLog(dir).note(context.DeadlineExceeded)
	if after, _ := os.ReadFile(LogPath(dir)); string(after) != string(before) {
		t.Error("logged again after a restart")
	}
	if err := Forget(dir); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(dir, "metrics.log")); !os.IsNotExist(err) {
		t.Error("the log was kept")
	}
}

func TestReportStopsOnceItsProgramIsReplaced(t *testing.T) {
	bin := t.TempDir()
	write := func(path string) {
		t.Helper()
		if err := os.WriteFile(path, []byte(path), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	rename := func(from, to string) {
		t.Helper()
		if err := os.Rename(from, to); err != nil {
			t.Fatal(err)
		}
	}
	old, fresh, link := filepath.Join(bin, "1.0"), filepath.Join(bin, "1.1"), filepath.Join(bin, "runintosh")
	write(old)
	write(fresh)
	for name, replace := range map[string]func(){
		// As `runintosh update` does.
		"renamed over": func() { write(link + ".new"); rename(link+".new", link) },
		// As Homebrew does.
		"relinked": func() {
			if err := os.Symlink(fresh, link+".new"); err != nil {
				t.Fatal(err)
			}
			rename(link+".new", link)
		},
	} {
		t.Run(name, func(t *testing.T) {
			_ = os.Remove(link)
			if err := os.Symlink(old, link); err != nil {
				t.Fatal(err)
			}
			watch, checked := watchProgram(link), make(chan struct{})
			srv, got := service(t, nil)
			tick, stop := reporting(t, srv.URL, nil, func(c *collector) {
				c.replaced = func() bool { r := watch(); checked <- struct{}{}; return r }
			})
			// Returns once the program was checked, so that changes to it don't race.
			sample := tick
			tick = func() { t.Helper(); sample(); <-checked }
			tick()
			// Missing for a moment, part way through an upgrade.
			rename(link, link+".gone")
			tick()
			rename(link+".gone", link)
			tick()
			replace()
			tick()
			// What was pending is sent without being told to stop.
			if n := len(points(t, next(t, got))["runintosh.mac.memory.limit"]); n != 4 {
				t.Fatalf("%d samples", n)
			}
			// An error, so that the login item starts the new program.
			if err := stop(); !errors.Is(err, errReplaced) {
				t.Errorf("ended with %v", err)
			}
		})
	}
}

func TestAStalledRequestLeavesTheLastOneATry(t *testing.T) {
	var requests atomic.Int32
	hang := make(chan struct{})
	srv, got := service(t, func() {
		if requests.Add(1) == 1 {
			<-hang
		}
	})
	t.Cleanup(func() { close(hang) })
	tick, stop := reporting(t, srv.URL, nil)
	for range perRequest {
		tick()
	}
	next(t, got) // now stalled
	tick()
	began := time.Now()
	stop()
	if waited := time.Since(began); waited > lastSend+2*time.Second {
		t.Fatalf("waited %v", waited)
	}
	if n := len(points(t, next(t, got))["runintosh.mac.cpu.utilization"]); n != 1 {
		t.Fatalf("%d samples", n)
	}
}

// The login item restarts the reporter unless it ends without an error.
func TestOnlyMetricsBeingOffEndsTheReporterWell(t *testing.T) {
	t.Setenv("XDG_DATA_HOME", t.TempDir())
	path := filepath.Join(t.TempDir(), "config.json")
	cfg := config.Config{}
	if err := config.Save(path, cfg); err != nil {
		t.Fatal(err)
	}
	if err := Report(context.Background(), []string{"--config", path}, "v1", io.Discard); err != nil {
		t.Errorf("with metrics off: %v", err)
	}
	cfg.Metrics = &config.Metrics{Endpoint: "http://127.0.0.1:1/v1/metrics"}
	if err := config.Save(path, cfg); err != nil {
		t.Fatal(err)
	}
	stopped, cancel := context.WithCancel(context.Background())
	cancel()
	if err := Report(stopped, []string{"--config", path}, "v1", io.Discard); !errors.Is(err, context.Canceled) {
		t.Errorf("stopped: %v", err)
	}
}

func TestAHungToolIsGivenUpOn(t *testing.T) {
	defer func(was time.Duration) { toolTimeout = was }(toolTimeout)
	toolTimeout = 100 * time.Millisecond
	began := time.Now()
	if _, err := output(context.Background(), "/bin/sleep", "10"); err == nil || time.Since(began) > 5*time.Second {
		t.Fatalf("after %v: %v", time.Since(began), err)
	}
}
