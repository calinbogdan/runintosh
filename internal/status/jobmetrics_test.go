package status

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	metrics "go.opentelemetry.io/proto/slim/otlp/metrics/v1"
	"google.golang.org/protobuf/proto"

	"github.com/calinbogdan/runintosh/internal/runner"
)

// jobSeries returns the runintosh.job.* values in a request. A series is its
// metric and attributes; the inner key is seconds after now.
func jobSeries(t *testing.T, r received, into map[string]map[int]float64) {
	t.Helper()
	for name, all := range points(t, r) {
		short, ok := strings.CutPrefix(name, "runintosh.job.")
		if !ok {
			continue
		}
		for _, p := range all {
			var attrs []string
			for _, a := range p.Attributes {
				attrs = append(attrs, a.Key+"="+a.Value.GetStringValue())
			}
			slices.Sort(attrs)
			key := short + " " + strings.Join(attrs, ",")
			if into[key] == nil {
				into[key] = map[int]float64{}
			}
			v := p.GetAsDouble()
			if n, ok := p.Value.(*metrics.NumberDataPoint_AsInt); ok {
				v = float64(n.AsInt)
			}
			at := int(time.Unix(0, int64(p.TimeUnixNano)).Sub(now) / time.Second)
			if _, twice := into[key][at]; twice {
				t.Errorf("%s was sent twice for %d", key, at)
			}
			into[key][at] = v
		}
	}
}

// jobs samples c the given number of times, stops it, and returns the job
// series and everything that was sent.
func jobs(t *testing.T, c *collector, samples int) (map[string]map[int]float64, string) {
	t.Helper()
	srv, got := service(t, nil)
	tick, stop := start(t, c, srv.URL, nil)
	out, sent := map[string]map[int]float64{}, ""
	read := func(r received) {
		jobSeries(t, r, out)
		data, _ := proto.Marshal(r.body)
		sent += string(data)
	}
	for i := range samples {
		tick()
		if i%perRequest == perRequest-1 {
			read(next(t, got))
		}
	}
	stop()
	for len(got) > 0 {
		read(<-got)
	}
	return out, sent
}

// scripted makes c's nth process list, counting from 1, come from ps.
func scripted(c *collector, ps func(n int) string) {
	n := 0
	c.processes = func(context.Context) ([]process, error) {
		n++
		return parseProcesses(ps(n)), nil
	}
}

func checkAll(t *testing.T, got, want map[string]map[int]float64) {
	t.Helper()
	for series := range got {
		if want[series] == nil {
			t.Errorf("unwanted %s %v", series, got[series])
		}
	}
	for series, w := range want {
		check(t, got, series, w)
	}
}

// at is a log's time, seconds after now.
func at(seconds int) string {
	return now.Add(time.Duration(seconds) * time.Second).Format("2006-01-02 15:04:05Z")
}

func running(seconds int, name string) string {
	return "[x] WRITE LINE: " + at(seconds) + ": Running job: " + name + "\n"
}

func completed(seconds int, name, result string) string {
	return "[x] WRITE LINE: " + at(seconds) + ": Job " + name + " completed with result: " + result + "\n"
}

// workerFile names the log of a worker started seconds after now.
func workerFile(seconds int) string {
	return "_diag/Worker_" + now.Add(time.Duration(seconds)*time.Second).Format("20060102-150405") + "-utc.log"
}

func message(name string) string { return strings.ReplaceAll(jobMessage, "Build and test", name) }

const listenerFile = "_diag/Runner_20261224-090000-utc.log"

// jobPS lists a runner's listener, and its worker with one child.
func jobPS(dir string, pid, age int, workerCPU, childCPU float64, workerKB, childKB int) string {
	etime := func(s int) string { return time.Time{}.Add(time.Duration(s) * time.Second).Format("04:05") }
	return line(51, 1, 51, "01:00:00", 1, 1024, dir+"/bin/Runner.Listener run") +
		line(pid, 51, 51, etime(age), workerCPU, workerKB, dir+"/bin/Runner.Worker spawnclient 1 2") +
		line(pid+1, pid, 51, etime(age), childCPU, childKB, "node")
}

const (
	liveAttrs = "job=Build and test,repository=me/app,runner=mini,workflow=CI"
	doneAttrs = "job=Build and test,repository=me/app,result=Succeeded,runner=mini,workflow=CI"
)

func TestReportsAJob(t *testing.T) {
	c, write := setUp(t, nil)
	dir := runner.Dir(c.dataDir, 1)
	scripted(c, func(n int) string {
		switch n {
		case 1: // at +10s; the job started at +5s
			write(listenerFile, running(5, "Build and test"))
			write(workerFile(5), message("Build and test")+
				"[x INFO StepsRunner] Processing step: DisplayName='Secret step'\n")
			return jobPS(dir, 60, 5, 1, 2, 1024, 2048)
		case 2:
			return jobPS(dir, 60, 15, 2, 6, 1024, 4096)
		case 3:
			return jobPS(dir, 60, 25, 2, 7, 1024, 1024)
		case 4:
			write(listenerFile, completed(37, "Build and test", "Succeeded"))
		}
		return ""
	})
	got, sent := jobs(t, c, 12)
	checkAll(t, got, map[string]map[int]float64{
		// 5 cores-seconds, then 1, over 10 seconds of 10 cores.
		"cpu.utilization " + liveAttrs: {20: 0.05, 30: 0.01},
		"memory.usage " + liveAttrs:    {10: 3 << 20, 20: 5 << 20, 30: 2 << 20},
		"duration " + doneAttrs:        {37: 32},
		"cpu.time " + doneAttrs:        {37: 9},
		"memory.peak " + doneAttrs:     {37: 5 << 20},
	})
	for _, private := range []string{"fix-login", "12/merge", "Secret step"} {
		if strings.Contains(sent, private) {
			t.Errorf("sent %q", private)
		}
	}
}

func TestReportsEveryFinishedJob(t *testing.T) {
	c, write := setUp(t, nil)
	write(listenerFile, running(-60, "old")+completed(-50, "old", "Succeeded")+running(-40, "older")+completed(-30, "older", "Failed"))
	write(workerFile(-60), message("old"))
	scripted(c, func(n int) string {
		switch n {
		case 1: // five jobs, too short to be sampled
			for i, name := range []string{"a", "b", "c", "d", "a"} {
				write(listenerFile, running(2*i, name)+completed(2*i+1, name, "Succeeded"))
				switch name {
				case "c": // its log is gone
				case "d": // and this one can't be read
					write(workerFile(2*i), strings.Replace(message(name), `"t": 2`, `"t": ***`, 1))
				default:
					write(workerFile(2*i), message(name))
				}
			}
			write(listenerFile, running(9, "rotated"))
		case 2: // the runner has updated itself
			write("_diag/Runner_20261224-100515-utc.log", completed(15, "rotated", "Canceled"))
		}
		return ""
	})
	got, _ := jobs(t, c, 6)
	series := func(job, result, workflow string) string {
		if workflow != "" {
			workflow = ",workflow=" + workflow
		}
		return "duration job=" + job + ",repository=me/app,result=" + result + ",runner=mini" + workflow
	}
	checkAll(t, got, map[string]map[int]float64{
		series("a", "Succeeded", "CI"):    {1: 1, 9: 1},
		series("b", "Succeeded", "CI"):    {3: 1},
		series("c", "Succeeded", ""):      {5: 1},
		series("d", "Succeeded", ""):      {7: 1},
		series("rotated", "Canceled", ""): {15: 6},
	})
}

func TestJobAlreadyRunningHasNoCPUTime(t *testing.T) {
	c, write := setUp(t, nil)
	dir := runner.Dir(c.dataDir, 1)
	write(listenerFile, running(-60, "Build and test"))
	write(workerFile(-59), message("Build and test"))
	scripted(c, func(n int) string {
		if n < 3 {
			return jobPS(dir, 60, 59+10*n, float64(n), 1, 1024, 1024)
		}
		write(listenerFile, completed(25, "Build and test", "Succeeded"))
		return ""
	})
	got, _ := jobs(t, c, 6)
	checkAll(t, got, map[string]map[int]float64{
		"cpu.utilization " + liveAttrs: {20: 0.01},
		"memory.usage " + liveAttrs:    {10: 2 << 20, 20: 2 << 20},
		"duration " + doneAttrs:        {25: 85},
		"memory.peak " + doneAttrs:     {25: 2 << 20},
	})
}

// The second job has the same name, and its worker the same process ID.
func TestBackToBackJobsStayApart(t *testing.T) {
	c, write := setUp(t, nil)
	dir := runner.Dir(c.dataDir, 1)
	scripted(c, func(n int) string {
		switch n {
		case 1:
			write(listenerFile, running(5, "Build and test"))
			write(workerFile(5), message("Build and test"))
			return jobPS(dir, 60, 5, 1, 2, 1024, 8192)
		case 2:
			write(listenerFile, completed(12, "Build and test", "Succeeded")+running(13, "Build and test"))
			write(workerFile(13), strings.Replace(message("Build and test"), `"v": "CI"`, `"v": "Nightly"`, 1))
			return jobPS(dir, 60, 7, 3, 4, 1024, 1024)
		case 3:
			write(listenerFile, completed(27, "Build and test", "Failed"))
		}
		return ""
	})
	got, _ := jobs(t, c, 6)
	second := strings.Replace(doneAttrs, "result=Succeeded", "result=Failed", 1)
	second = strings.Replace(second, "workflow=CI", "workflow=Nightly", 1)
	nightly := strings.Replace(liveAttrs, "workflow=CI", "workflow=Nightly", 1)
	checkAll(t, got, map[string]map[int]float64{
		"memory.usage " + liveAttrs:  {10: 9 << 20},
		"memory.usage " + nightly:    {20: 2 << 20},
		"cpu.utilization " + nightly: {20: 0.07},
		"duration " + doneAttrs:      {12: 7},
		"cpu.time " + doneAttrs:      {12: 3},
		"memory.peak " + doneAttrs:   {12: 9 << 20},
		"duration " + second:         {27: 14},
		"cpu.time " + second:         {27: 7},
		"memory.peak " + second:      {27: 2 << 20},
	})
}

func TestReportsJobsOfAnAddedRunnerAndAtStop(t *testing.T) {
	c, write := setUp(t, nil)
	scripted(c, func(n int) string {
		if n == 1 {
			second := addRunner(t, c, 2, "mini-2")
			if err := os.MkdirAll(filepath.Join(second, "_diag"), 0o700); err != nil {
				t.Fatal(err)
			}
			log := running(-30, "gone") + completed(-20, "gone", "Succeeded") +
				running(1, "x") + completed(2, "x", "Succeeded") + running(3, "y") + completed(4, "y", "Succeeded")
			if err := os.WriteFile(filepath.Join(second, listenerFile), []byte(log), 0o600); err != nil {
				t.Fatal(err)
			}
		}
		return ""
	})
	srv, got := service(t, nil)
	tick, stop := start(t, c, srv.URL, nil)
	tick()
	tick()
	tick() // the second sample is done once this is accepted
	// Ends after the last sample, or during it: either way it is sent.
	write(listenerFile, running(21, "last")+completed(22, "last", "Succeeded"))
	stop()
	out := map[string]map[int]float64{}
	jobSeries(t, next(t, got), out)
	checkAll(t, out, map[string]map[int]float64{
		"duration job=x,repository=me/app,result=Succeeded,runner=mini-2":  {2: 1},
		"duration job=y,repository=me/app,result=Succeeded,runner=mini-2":  {4: 1},
		"duration job=last,repository=me/app,result=Succeeded,runner=mini": {22: 1},
	})
}

// The reporter's start and the end of a job can share a second.
func TestAJobEndingAsTheReporterStartsIsSentOnce(t *testing.T) {
	c, write := setUp(t, nil)
	scripted(c, func(int) string { return "" })
	// Started half way through second 0.
	write(listenerFile, running(-10, "before")+completed(0, "before", "Succeeded"))
	srv, got := service(t, nil)
	tick, stop := start(t, c, srv.URL, nil, func(c *collector) {
		clock, started := c.now, false
		c.now = func() time.Time {
			at := clock().Add(500 * time.Millisecond)
			if !started {
				started = true
				// Logged after the start was noted, before the logs are read.
				write(listenerFile, running(1, "during")+completed(1, "during", "Succeeded"))
			}
			return at
		}
	})
	tick()
	stop()
	out := map[string]map[int]float64{}
	jobSeries(t, next(t, got), out)
	checkAll(t, out, map[string]map[int]float64{
		"duration job=during,repository=me/app,result=Succeeded,runner=mini": {1: 0},
	})
}
