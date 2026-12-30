package status

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"flag"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"

	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/exporters/otlp/otlpmetric/otlpmetrichttp"
	"go.opentelemetry.io/otel/sdk/instrumentation"
	"go.opentelemetry.io/otel/sdk/metric/metricdata"
	"go.opentelemetry.io/otel/sdk/resource"

	"github.com/calinbogdan/runintosh/internal/config"
)

const (
	sampleEvery = 10 * time.Second
	perRequest  = 6 // one request a minute
	// lastSend is how long stopping may wait for what is left to be sent.
	lastSend   = 3 * time.Second
	hostIDFile = "host-id"
)

// Report executes `runintosh report`, the reporter that a login item runs.
func Report(ctx context.Context, args []string, version string, out io.Writer) error {
	fs := flag.NewFlagSet("runintosh report", flag.ContinueOnError)
	fs.SetOutput(out)
	fs.Usage = func() {
		fmt.Fprint(out, "Send this Mac's metrics to the service chosen in init, until stopped. A login item runs this.\n\nUsage: runintosh report [--config file]\n\n")
		fs.PrintDefaults()
	}
	path := fs.String("config", "", "config `file` (default ~/.config/runintosh/config.json)")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if fs.NArg() > 0 {
		return fmt.Errorf("unexpected argument %q", fs.Arg(0))
	}
	if *path == "" {
		p, err := config.DefaultPath()
		if err != nil {
			return err
		}
		*path = p
	}
	cfg, err := config.Load(*path)
	if err != nil {
		return err
	}
	if cfg.Metrics == nil {
		return errors.New("metrics are off; turn them on with: runintosh init")
	}
	saved, err := config.LoadHeaders(*path)
	if err != nil {
		return err
	}
	headers, err := config.ParseHeaders(saved)
	if err != nil {
		return err
	}
	dir, err := config.DataDir()
	if err != nil {
		return err
	}
	exp, err := newExporter(ctx, cfg.Metrics.Endpoint, headers)
	if err != nil {
		return err
	}
	ticker := time.NewTicker(sampleEvery)
	defer ticker.Stop()
	c := newCollector(dir)
	// The login item starts the new program once this one ends.
	if program, err := os.Executable(); err == nil {
		c.replaced = watchProgram(program)
	}
	c.report(ctx, ticker.C, exp, identity(ctx, dir, version, localName(ctx)))
	return nil
}

// report samples at each tick and sends the samples a minute at a time, until
// ctx ends or the program is replaced. Sending runs apart, so that a slow service can't delay sampling.
func (c *collector) report(ctx context.Context, ticks <-chan time.Time, exp sender, from *resource.Resource) {
	sending, cancel := context.WithCancel(context.WithoutCancel(ctx))
	defer cancel()
	// Room for one batch besides the one being sent; more are dropped.
	queue, done := make(chan []Snapshot, 1), make(chan struct{})
	go func() {
		defer close(done)
		log := newLog(c.dataDir)
		for batch := range queue {
			// Failed readings are dropped, not kept or written to disk.
			err := exp.send(sending, readings(from, batch))
			// Cut short by stopping says nothing about the service.
			if sending.Err() == nil {
				log.note(err)
			}
		}
	}()

	c.cpu() // the counters need a starting point
	var batch []Snapshot
	for replaced := false; !replaced && ctx.Err() == nil; {
		select {
		case <-ctx.Done():
		case <-ticks:
			batch = append(batch, c.macSample(ctx))
			if len(batch) == perRequest {
				select {
				case queue <- batch:
				default:
				}
				batch = nil
			}
			replaced = c.replaced != nil && c.replaced()
		}
	}

	timeout := time.AfterFunc(lastSend, cancel)
	defer timeout.Stop()
	if len(batch) > 0 {
		select {
		case queue <- batch:
		case <-sending.Done():
		}
	}
	close(queue)
	<-done
}

// macSample reads the whole Mac.
func (c *collector) macSample(ctx context.Context) Snapshot {
	// A sample that is being taken when told to stop is still worth having.
	ctx = context.WithoutCancel(ctx)
	s := Snapshot{At: c.now(), Mac: macUsage(ctx, nil, c.cores, c.dataDir)}
	s.Mac.CPU = c.cpu()
	return s
}

// cpu is the whole Mac's use in percent since the previous call, from the
// system's counters: ps averages over up to a minute.
func (c *collector) cpu() float64 {
	ticks, ok := c.cpuTicks()
	if !ok {
		c.ticks = nil
		return unknown
	}
	previous := c.ticks
	c.ticks = &ticks
	if previous == nil {
		return unknown
	}
	var total, idle uint32
	for i := range ticks {
		d := ticks[i] - previous[i] // still right when a counter wraps
		total += d
		if i == idleTicks {
			idle = d
		}
	}
	if total == 0 {
		return unknown
	}
	return 100 * float64(total-idle) / float64(total)
}

// readings turns samples into gauges, one data point for each sample. A number
// that couldn't be read is left out.
func readings(from *resource.Resource, samples []Snapshot) *metricdata.ResourceMetrics {
	var cpu []metricdata.DataPoint[float64]
	var used, limit, free []metricdata.DataPoint[int64]
	bytes := func(to *[]metricdata.DataPoint[int64], at time.Time, v int64) {
		if v != unknown {
			*to = append(*to, metricdata.DataPoint[int64]{Time: at, Value: v})
		}
	}
	for _, s := range samples {
		if s.Mac.CPU != unknown {
			cpu = append(cpu, metricdata.DataPoint[float64]{Time: s.At, Value: s.Mac.CPU / 100})
		}
		bytes(&used, s.At, s.Mac.MemoryUsed)
		bytes(&limit, s.At, s.Mac.MemoryTotal)
		bytes(&free, s.At, s.Mac.DiskFree)
	}
	var all []metricdata.Metrics
	add := func(name, unit string, data metricdata.Aggregation, points int) {
		if points > 0 {
			all = append(all, metricdata.Metrics{Name: "runintosh." + name, Unit: unit, Data: data})
		}
	}
	add("mac.cpu.utilization", "1", metricdata.Gauge[float64]{DataPoints: cpu}, len(cpu))
	add("mac.memory.usage", "By", metricdata.Gauge[int64]{DataPoints: used}, len(used))
	add("mac.memory.limit", "By", metricdata.Gauge[int64]{DataPoints: limit}, len(limit))
	add("mac.disk.free", "By", metricdata.Gauge[int64]{DataPoints: free}, len(free))
	return &metricdata.ResourceMetrics{
		Resource:     from,
		ScopeMetrics: []metricdata.ScopeMetrics{{Scope: instrumentation.Scope{Name: "runintosh"}, Metrics: all}},
	}
}

// newExporter sends to exactly this URL with exactly these headers. Every
// option that an OTEL_* variable could set is given here.
func newExporter(ctx context.Context, endpoint string, headers map[string]string) (sender, error) {
	u, err := url.Parse(endpoint)
	if err != nil {
		return sender{}, errors.New("the metrics URL can't be read")
	}
	last := &exactly{url: u}
	exp, err := otlpmetrichttp.New(ctx,
		otlpmetrichttp.WithEndpointURL(endpoint),
		otlpmetrichttp.WithHeaders(headers),
		// Without this, OTEL_EXPORTER_OTLP_CERTIFICATE breaks an http URL.
		otlpmetrichttp.WithTLSClientConfig(nil),
		otlpmetrichttp.WithCompression(otlpmetrichttp.NoCompression),
		otlpmetrichttp.WithRetry(otlpmetrichttp.RetryConfig{
			Enabled: true, InitialInterval: time.Second, MaxInterval: 5 * time.Second, MaxElapsedTime: 20 * time.Second,
		}),
		otlpmetrichttp.WithHTTPClient(&http.Client{
			Timeout:   10 * time.Second,
			Transport: last,
			// A redirect could take the key somewhere else.
			CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
		}),
	)
	return sender{exp, last}, err
}

// exactly sends each request to the URL as given: the exporter would drop its query.
// It remembers how the last attempt went.
type exactly struct {
	url    *url.URL
	status int
	err    error
}

func (e *exactly) RoundTrip(r *http.Request) (*http.Response, error) {
	r = r.Clone(r.Context())
	r.URL, r.Host = e.url, e.url.Host
	resp, err := http.DefaultTransport.RoundTrip(r)
	if err != nil {
		// Running out of time doesn't replace the reason found before.
		if r.Context().Err() == nil {
			e.status, e.err = 0, err
		} else if e.status == 0 && e.err == nil {
			e.err = context.Canceled
		}
		return nil, temporary{err}
	}
	e.status, e.err = resp.StatusCode, nil
	return resp, nil
}

// temporary makes the exporter retry a service it couldn't reach.
type temporary struct{ error }

func (temporary) Temporary() bool { return true }
func (t temporary) Unwrap() error { return t.error }

// identity says which Mac and which runintosh a reading came from.
func identity(ctx context.Context, dataDir, version, host string) *resource.Resource {
	attrs := []attribute.KeyValue{
		attribute.String("service.name", "runintosh"),
		attribute.String("service.version", version),
	}
	if host != "" {
		attrs = append(attrs, attribute.String("host.name", host))
	}
	if id := hostID(dataDir); id != "" {
		attrs = append(attrs, attribute.String("host.id", id))
	}
	return resource.NewSchemaless(attrs...)
}

// hostID is a random ID kept in the data folder, so that two Macs with the same
// name stay apart. It returns "" if it can't be saved.
func hostID(dataDir string) string {
	path := filepath.Join(dataDir, hostIDFile)
	if data, err := os.ReadFile(path); err == nil && len(strings.TrimSpace(string(data))) > 0 {
		return strings.TrimSpace(string(data))
	}
	b := make([]byte, 16)
	rand.Read(b) // never fails
	id := hex.EncodeToString(b)
	if os.MkdirAll(dataDir, 0o700) != nil || os.WriteFile(path, []byte(id+"\n"), 0o600) != nil {
		return ""
	}
	return id
}

// Forget deletes what the reporter keeps in the data folder.
func Forget(dataDir string) error {
	for _, name := range []string{hostIDFile, logFile} {
		if err := os.Remove(filepath.Join(dataDir, name)); err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
	}
	return nil
}

func localName(ctx context.Context) string {
	out, err := output(ctx, "/usr/sbin/scutil", "--get", "LocalHostName")
	if err != nil {
		out, _ = os.Hostname()
	}
	return strings.TrimSpace(out)
}
