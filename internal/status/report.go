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
	"github.com/calinbogdan/runintosh/internal/runner"
)

const (
	sampleEvery = 10 * time.Second
	perRequest  = 6 // one request a minute
	// psTimeout keeps a hung ps from stopping the Mac's readings.
	psTimeout = 5 * time.Second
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
	c.startJobs()
	var batch []Snapshot
	for replaced := false; !replaced && ctx.Err() == nil; {
		select {
		case <-ctx.Done():
		case <-ticks:
			batch = append(batch, c.sample(ctx))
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

	// A job may have ended since the last sample.
	if ended := c.ended(c.measured); len(ended) > 0 {
		batch = append(batch, Snapshot{
			Mac:  Mac{CPU: unknown, MemoryUsed: unknown, MemoryTotal: unknown, DiskFree: unknown},
			load: load{limit: unknown, running: unknown, all: usage{unknown, unknown}, ended: ended},
		})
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

// load is what the runners are using at one sample. unknown marks what couldn't
// be read.
type load struct {
	limit, running int // registered runners, and those with a job
	all            usage
	runners        []runnerLoad // only those that are known to be up or stopped
	jobs           []runningJob
	ended          []endedJob // since the previous sample
}

// usage is CPU as a share of the whole Mac, and memory in bytes.
type usage struct {
	cpu    float64
	memory int64
}

type runnerLoad struct {
	name, repo string
	up         bool
	usage
}

// sample reads the whole Mac, its runners and their jobs. It leaves the job
// history alone.
func (c *collector) sample(ctx context.Context) Snapshot {
	// A sample that is being taken when told to stop is still worth having.
	ctx = context.WithoutCancel(ctx)
	s := Snapshot{At: c.now()}
	s.load = c.runnerLoad(ctx, s.At)
	// After ps, so that a job which has left it is found in the logs.
	s.load.ended = c.ended(s.At)
	s.Mac = macUsage(ctx, nil, c.cores, c.dataDir)
	s.Mac.CPU = c.cpu()
	return s
}

func (c *collector) runnerLoad(ctx context.Context, at time.Time) load {
	out := load{limit: unknown, running: unknown, all: usage{unknown, unknown}}
	// Read every time, as setup adds and removes runners.
	runners, err := runner.LoadAll(c.dataDir)
	if err != nil {
		return out
	}
	out.limit = len(runners)
	ctx, cancel := context.WithTimeout(ctx, psTimeout)
	defer cancel()
	all, err := c.processes(ctx)
	if err != nil {
		return out
	}
	timed := c.measure(all, at)
	out.running, out.all.memory = 0, 0
	if timed {
		out.all.cpu = 0
	}
	for _, r := range runners {
		state, listener, worker := find(r, all)
		one := runnerLoad{name: r.Name, repo: r.Repo, up: state != stopped, usage: usage{unknown, unknown}}
		if state == busy {
			out.running++
			out.jobs = append(out.jobs, c.running(r, all, *worker, at, timed))
		}
		root := listener
		if root == nil {
			root = worker
		}
		if root != nil {
			var used time.Duration
			one.memory = 0
			for _, p := range runnerTree(all, *root) {
				used += max(0, p.used)
				one.memory += p.memory
			}
			out.all.memory += one.memory
			if timed {
				one.cpu = c.share(used)
				out.all.cpu = min(1, out.all.cpu+one.cpu)
			}
		}
		out.runners = append(out.runners, one)
	}
	return out
}

// measure sets what each process used since the previous call, from the
// difference in its CPU time: ps's percentage averages over up to a minute. It
// reports whether there was an earlier call to compare with. A process that
// starts and ends between two calls is missed, so sums lean low.
func (c *collector) measure(all []process, at time.Time) bool {
	c.elapsed = at.Sub(c.measured)
	timed := c.previous != nil && c.elapsed > 0
	next := make(map[int]time.Duration, len(all))
	for i := range all {
		p := &all[i]
		before, seen := c.previous[p.pid]
		p.used = unknown
		if p.cpuTime == unknown {
			continue
		}
		next[p.pid] = p.cpuTime
		switch {
		case !timed:
		// Younger than the interval: new, even if an ended process had its ID.
		case p.age < c.elapsed:
			p.used = p.cpuTime
		case seen:
			p.used = max(0, p.cpuTime-before)
		}
	}
	c.previous, c.measured = next, at
	return timed
}

// share is CPU time as a share of what all cores had since the previous sample.
func (c *collector) share(used time.Duration) float64 {
	return min(1, used.Seconds()/c.elapsed.Seconds()/float64(c.cores))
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
	var allCPU, runnerCPU []metricdata.DataPoint[float64]
	var allMemory, running, registered, up, runnerMemory []metricdata.DataPoint[int64]
	var jobCPU, duration, cpuTime []metricdata.DataPoint[float64]
	var jobMemory, peak []metricdata.DataPoint[int64]
	whole := func(to *[]metricdata.DataPoint[int64], at time.Time, v int64, attrs ...attribute.KeyValue) {
		if v != unknown {
			*to = append(*to, metricdata.DataPoint[int64]{Attributes: attribute.NewSet(attrs...), Time: at, Value: v})
		}
	}
	share := func(to *[]metricdata.DataPoint[float64], at time.Time, v float64, attrs ...attribute.KeyValue) {
		if v != unknown {
			*to = append(*to, metricdata.DataPoint[float64]{Attributes: attribute.NewSet(attrs...), Time: at, Value: v})
		}
	}
	for _, s := range samples {
		if s.Mac.CPU != unknown {
			cpu = append(cpu, metricdata.DataPoint[float64]{Time: s.At, Value: s.Mac.CPU / 100})
		}
		whole(&used, s.At, s.Mac.MemoryUsed)
		whole(&limit, s.At, s.Mac.MemoryTotal)
		whole(&free, s.At, s.Mac.DiskFree)
		share(&allCPU, s.At, s.load.all.cpu)
		whole(&allMemory, s.At, s.load.all.memory)
		whole(&running, s.At, int64(s.load.running))
		whole(&registered, s.At, int64(s.load.limit))
		for _, r := range s.load.runners {
			attrs := []attribute.KeyValue{attribute.String("runner", r.name), attribute.String("repository", r.repo)}
			var on int64
			if r.up {
				on = 1
			}
			whole(&up, s.At, on, attrs...)
			share(&runnerCPU, s.At, r.cpu, attrs...)
			whole(&runnerMemory, s.At, r.memory, attrs...)
		}
		for _, j := range s.load.jobs {
			share(&jobCPU, s.At, j.cpu, j.attributes()...)
			whole(&jobMemory, s.At, j.memory, j.attributes()...)
		}
		// At the time each ended, so that two alike don't become one.
		for _, j := range s.load.ended {
			share(&duration, j.at, j.duration.Seconds(), j.attributes()...)
			if j.used != unknown {
				share(&cpuTime, j.at, j.used.Seconds(), j.attributes()...)
			}
			whole(&peak, j.at, j.peak, j.attributes()...)
		}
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
	add("runners.cpu.utilization", "1", metricdata.Gauge[float64]{DataPoints: allCPU}, len(allCPU))
	add("runners.memory.usage", "By", metricdata.Gauge[int64]{DataPoints: allMemory}, len(allMemory))
	add("jobs.running", "{job}", metricdata.Gauge[int64]{DataPoints: running}, len(running))
	add("jobs.limit", "{job}", metricdata.Gauge[int64]{DataPoints: registered}, len(registered))
	add("runner.up", "1", metricdata.Gauge[int64]{DataPoints: up}, len(up))
	add("runner.cpu.utilization", "1", metricdata.Gauge[float64]{DataPoints: runnerCPU}, len(runnerCPU))
	add("runner.memory.usage", "By", metricdata.Gauge[int64]{DataPoints: runnerMemory}, len(runnerMemory))
	add("job.cpu.utilization", "1", metricdata.Gauge[float64]{DataPoints: jobCPU}, len(jobCPU))
	add("job.memory.usage", "By", metricdata.Gauge[int64]{DataPoints: jobMemory}, len(jobMemory))
	add("job.duration", "s", metricdata.Gauge[float64]{DataPoints: duration}, len(duration))
	add("job.cpu.time", "s", metricdata.Gauge[float64]{DataPoints: cpuTime}, len(cpuTime))
	add("job.memory.peak", "By", metricdata.Gauge[int64]{DataPoints: peak}, len(peak))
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
