package status

import (
	"context"
	"fmt"
	"strings"
	"time"
	"unicode"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"

	"github.com/calinbogdan/runintosh/internal/ledger"
)

var (
	bold   = lipgloss.NewStyle().Bold(true)
	faint  = lipgloss.NewStyle().Faint(true)
	green  = lipgloss.NewStyle().Foreground(lipgloss.Color("2"))
	yellow = lipgloss.NewStyle().Foreground(lipgloss.Color("3"))
	red    = lipgloss.NewStyle().Foreground(lipgloss.Color("1"))
)

// view lays out a snapshot, without a newline at the end.
func view(s Snapshot) string {
	var lines []string
	add := func(format string, args ...any) { lines = append(lines, fmt.Sprintf(format, args...)) }

	add("%s   CPU %.0f%%   Memory %s of %s   Disk %s free", bold.Render("This Mac"),
		s.Mac.CPU, size(s.Mac.MemoryUsed), size(s.Mac.MemoryTotal), diskSize(s.Mac.DiskFree))
	for _, r := range s.Runners {
		add("")
		add("%s   %s   %s", bold.Render(clean(r.Name)), stateStyle(r.State).Render("● "+string(r.State)), faint.Render(clean(r.Repo)))
		if j := r.Job; j != nil {
			add("  Job       %s", bold.Render(clean(j.Name)))
			// A runner can serve only its own repo today, but the job is the authority.
			if j.Repo != r.Repo {
				add("  Repo      %s", clean(j.Repo))
			}
			add("  Workflow  %s", clean(j.Workflow))
			add("  Branch    %s", clean(j.Branch))
			step := j.Step
			if step == "" && j.Workflow != "" {
				step = "Setting up"
			}
			add("  Step      %s", clean(step))
			add("  Running   %s   CPU %.0f%%   Memory %s", duration(s.At.Sub(j.Started)), j.CPU, size(j.Memory))
		}
	}
	if len(s.Finished) > 0 {
		add("")
		add("%s", bold.Render("Last finished"))
	}
	for _, f := range s.Finished {
		took := "unknown time"
		if !f.Started.IsZero() {
			took = duration(f.Ended.Sub(f.Started))
		}
		add("  %s   %s in %s, %s ago   %s", clean(f.Name), resultText(f.Result), took,
			ago(s.At.Sub(f.Ended)), faint.Render(clean(f.Runner)))
	}
	add("")
	lines = append(lines, savings(s.Savings)...)
	return strings.Join(lines, "\n")
}

// savings compares this Mac with GitHub's runners. It doesn't say "saved":
// GitHub includes some free use, which this Mac can't see.
func savings(s *ledger.Summary) []string {
	const title = "GitHub Actions equivalent"
	if s == nil {
		return []string{bold.Render(title) + "   unknown"}
	}
	line := fmt.Sprintf("%s   %s this month   %s all time", bold.Render(title), ledger.Dollars(s.Month), ledger.Dollars(s.AllTime))
	switch {
	case s.MonthGuessed:
		line += faint.Render("   (estimates)")
	case s.AllTimeGuessed:
		line += faint.Render(" (estimate)")
	}
	lines := []string{line}
	if s.Compared > 0 {
		how := duration(s.Faster) + " less"
		if s.Faster < 0 {
			how = duration(-s.Faster) + " slower"
		}
		lines = append(lines, fmt.Sprintf("%-*s   %s than on GitHub this month", len(title), "Running time", how))
	}
	return lines
}

func stateStyle(s state) lipgloss.Style {
	switch s {
	case busy:
		return yellow
	case idle:
		return green
	}
	return red
}

func resultText(r string) string {
	switch r {
	case "Succeeded", "SucceededWithIssues":
		return green.Render("succeeded")
	case "Failed", "Abandoned":
		return red.Render(strings.ToLower(r))
	case "Canceled":
		return yellow.Render("cancelled")
	}
	return strings.ToLower(clean(r))
}

// clean makes text from a job safe to print: workflows choose these names, and
// control characters could take over the terminal.
func clean(s string) string {
	s = strings.TrimSpace(strings.Map(func(r rune) rune {
		if !unicode.IsPrint(r) {
			return -1
		}
		return r
	}, s))
	if s == "" {
		return "unknown"
	}
	return s
}

// size uses 1024-based units, as Activity Monitor does for memory.
func size(n int64) string {
	switch {
	case n < 0:
		return "unknown"
	case n < 1<<30:
		return fmt.Sprintf("%d MB", n>>20)
	}
	return fmt.Sprintf("%.1f GB", float64(n)/(1<<30))
}

// diskSize uses 1000-based units, as Finder does for disks.
func diskSize(n int64) string {
	if n < 0 {
		return "unknown"
	}
	return fmt.Sprintf("%.0f GB", float64(n)/1e9)
}

func duration(d time.Duration) string {
	s := int(max(0, d).Seconds())
	switch {
	case s < 60:
		return fmt.Sprintf("%ds", s)
	case s < 3600:
		return fmt.Sprintf("%dm %ds", s/60, s%60)
	}
	return fmt.Sprintf("%dh %dm", s/3600, s/60%60)
}

func ago(d time.Duration) string {
	switch h := int(d.Hours()); {
	case d < time.Minute:
		return "under a minute"
	case h < 1:
		return fmt.Sprintf("%d min", int(d.Minutes()))
	case h < 48:
		return fmt.Sprintf("%d h", h)
	default:
		return fmt.Sprintf("%d days", h/24)
	}
}

// live is the refreshing screen.
type live struct {
	ctx           context.Context
	collector     *collector
	last          Snapshot
	err           error
	width, height int
}

type (
	tick   struct{}
	result struct {
		snapshot Snapshot
		err      error
	}
)

func wait() tea.Cmd { return tea.Tick(refreshEvery, func(time.Time) tea.Msg { return tick{} }) }

func (l *live) Init() tea.Cmd { return wait() }

func (l *live) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.KeyMsg:
		if k := msg.String(); k == "q" || k == "ctrl+c" {
			return l, tea.Quit
		}
	case tea.WindowSizeMsg:
		l.width, l.height = msg.Width, msg.Height
	case tick:
		return l, func() tea.Msg {
			s, err := l.collector.snapshot(l.ctx)
			return result{s, err}
		}
	case result:
		// Wait only now, so that snapshots never overlap.
		if l.err = msg.err; l.err == nil {
			l.last = msg.snapshot
		}
		return l, wait()
	}
	return l, nil
}

func (l *live) View() string {
	if l.height == 0 {
		return "" // the size arrives right after the start
	}
	body := view(l.last)
	help := faint.Render("Press q to quit.")
	if lipgloss.Height(body)+2 > l.height {
		help = faint.Render("Press q to quit. Make the window taller to see everything.")
	}
	if l.err != nil {
		help = red.Render("Couldn't refresh: " + clean(l.err.Error()))
	}
	fit := lipgloss.NewStyle().MaxWidth(l.width)
	return fit.MaxHeight(max(1, l.height-2)).Render(body) + "\n\n" + fit.MaxHeight(1).Render(help)
}
