package status

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"time"
)

// unknown marks a number that couldn't be read.
const unknown = -1

// Mac is what the whole Mac is using, in percent and bytes.
type Mac struct {
	CPU                               float64
	MemoryUsed, MemoryTotal, DiskFree int64
}

type process struct {
	pid, parent, group int
	age                time.Duration
	cpuTime            time.Duration // used since it started
	used               time.Duration // since the previous sample; set by measure
	cpu                float64       // percent of one core
	memory             int64
	command            string
}

// toolTimeout keeps a hung system tool from stopping the reporter's readings.
var toolTimeout = 5 * time.Second

// output runs a system tool in the C locale, so that numbers use a decimal point.
func output(ctx context.Context, name string, args ...string) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, toolTimeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, name, args...)
	cmd.Env = append(os.Environ(), "LC_ALL=C")
	out, err := cmd.Output()
	if err != nil {
		return "", fmt.Errorf("running %s: %w", name, err)
	}
	return string(out), nil
}

func processes(ctx context.Context) ([]process, error) {
	out, err := output(ctx, "/bin/ps", "-axo", "pid=,ppid=,pgid=,etime=,time=,%cpu=,rss=,command=")
	if err != nil {
		return nil, err
	}
	return parseProcesses(out), nil
}

var psLine = regexp.MustCompile(`^\s*(\d+)\s+(\d+)\s+(\d+)\s+(\S+)\s+(\S+)\s+([\d.]+)\s+(\d+)\s+(.*)$`)

func parseProcesses(out string) []process {
	var all []process
	for l := range strings.Lines(out) {
		m := psLine.FindStringSubmatch(strings.TrimRight(l, "\n"))
		if m == nil {
			continue
		}
		p := process{age: parseAge(m[4]), cpuTime: parseCPUTime(m[5]), command: m[8]}
		p.pid, _ = strconv.Atoi(m[1])
		p.parent, _ = strconv.Atoi(m[2])
		p.group, _ = strconv.Atoi(m[3])
		p.cpu, _ = strconv.ParseFloat(m[6], 64)
		kb, _ := strconv.ParseInt(m[7], 10, 64)
		p.memory = kb << 10
		all = append(all, p)
	}
	return all
}

// parseAge reads ps's [[days-]hours:]minutes:seconds.
func parseAge(s string) time.Duration {
	days, rest, ok := strings.Cut(s, "-")
	if !ok {
		days, rest = "0", s
	}
	d, _ := strconv.Atoi(days)
	seconds := 0
	for _, part := range strings.Split(rest, ":") {
		n, _ := strconv.Atoi(part)
		seconds = seconds*60 + n
	}
	return time.Duration(d)*24*time.Hour + time.Duration(seconds)*time.Second
}

// parseCPUTime reads ps's minutes:seconds.hundredths.
func parseCPUTime(s string) time.Duration {
	minutes, seconds, ok := strings.Cut(s, ":")
	m, err := strconv.Atoi(minutes)
	sec, err2 := time.ParseDuration(seconds + "s")
	if !ok || err != nil || err2 != nil {
		return unknown
	}
	return time.Duration(m)*time.Minute + sec
}

// jobUsage adds up a job's worker and everything it started. cpu is in percent
// of one core.
func jobUsage(all []process, w process) (cpu float64, memory int64) {
	for _, p := range jobTree(all, w) {
		cpu += p.cpu
		memory += p.memory
	}
	return cpu, memory
}

// jobTree lists a process and everything it started.
func jobTree(all []process, w process) (tree []process) {
	children := map[int][]process{}
	next := []process{w}
	for _, p := range all {
		children[p.parent] = append(children[p.parent], p)
		// A background process whose parent has exited moves to launchd, but
		// stays in the runner's group. Older ones aren't from this job.
		if p.parent == 1 && p.group == w.group && p.age <= w.age && p.pid != w.pid {
			next = append(next, p)
		}
	}
	for len(next) > 0 {
		p := next[0]
		next = append(next[1:], children[p.pid]...)
		tree = append(tree, p)
	}
	return tree
}

// The scripts that start and restart Runner.Listener.
var wrapper = regexp.MustCompile(`runsvc\.sh|RunnerService\.js|run\.sh|run-helper\.sh`)

// runnerTree lists a runner's processes: from the scripts that started it down
// to everything its job started. p is its listener, or else its worker.
func runnerTree(all []process, p process) []process {
	for {
		i := slices.IndexFunc(all, func(q process) bool {
			return q.pid == p.parent && q.group == p.group && wrapper.MatchString(q.command)
		})
		if i < 0 {
			return jobTree(all, p)
		}
		p = all[i]
	}
}

func macUsage(ctx context.Context, all []process, cores int, dir string) Mac {
	m := Mac{MemoryUsed: unknown, MemoryTotal: unknown, DiskFree: unknown}
	for _, p := range all {
		m.CPU += p.cpu
	}
	m.CPU = min(100, m.CPU/float64(cores))
	if out, err := output(ctx, "/usr/bin/vm_stat"); err == nil {
		m.MemoryUsed = parseMemoryUsed(out)
	}
	if out, err := output(ctx, "/usr/sbin/sysctl", "-n", "hw.memsize"); err == nil {
		if n, err := strconv.ParseInt(strings.TrimSpace(out), 10, 64); err == nil {
			m.MemoryTotal = n
		}
	}
	var disk syscall.Statfs_t
	if syscall.Statfs(dir, &disk) == nil {
		m.DiskFree = int64(disk.Bavail) * int64(disk.Bsize)
	}
	return m
}

var (
	pageSize  = regexp.MustCompile(`page size of (\d+) bytes`)
	pageCount = regexp.MustCompile(`(?m)^"?([^":\n]+)"?:\s+(\d+)\.`)
)

// parseMemoryUsed counts memory the way Activity Monitor does: apps, wired and
// compressed, but not cached files.
func parseMemoryUsed(out string) int64 {
	size := pageSize.FindStringSubmatch(out)
	if size == nil {
		return unknown
	}
	pages := map[string]int64{}
	for _, m := range pageCount.FindAllStringSubmatch(out, -1) {
		pages[m[1]], _ = strconv.ParseInt(m[2], 10, 64)
	}
	used := -pages["Pages purgeable"]
	for _, k := range []string{"Anonymous pages", "Pages wired down", "Pages occupied by compressor"} {
		n, ok := pages[k]
		if !ok {
			return unknown
		}
		used += n
	}
	bytes, _ := strconv.ParseInt(size[1], 10, 64)
	return used * bytes
}
