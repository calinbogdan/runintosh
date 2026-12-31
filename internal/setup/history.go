package setup

import (
	"context"
	"encoding/xml"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/calinbogdan/runintosh/internal/config"
	"github.com/calinbogdan/runintosh/internal/github"
	"github.com/calinbogdan/runintosh/internal/ledger"
	"github.com/calinbogdan/runintosh/internal/status"
	"github.com/calinbogdan/runintosh/internal/workflow"
)

const recordLabel = "com.runintosh.record"

// Record executes `runintosh record`, which the login item runs every hour.
func Record(_ context.Context, args []string, out io.Writer) error {
	fs := flag.NewFlagSet("runintosh record", flag.ContinueOnError)
	fs.SetOutput(out)
	fs.Usage = func() {
		fmt.Fprintln(out, "Add finished jobs to this Mac's history. A login item runs this every hour, because the runner deletes its logs after 30 days.\n\nUsage: runintosh record")
	}
	if err := parse(fs, args, nil); err != nil {
		return err
	}
	dir, err := config.DataDir()
	if err != nil {
		return err
	}
	_, err = status.Record(dir)
	return err
}

// record saves the finished jobs. The history is a bonus, so a problem with it
// never stops a command.
func (c command) record() *ledger.Ledger {
	l, err := status.Record(c.dataDir)
	if err != nil {
		c.printf("Couldn't update the job history: %v", err)
	}
	return l
}

// keepRecording records until ctx ends, for runners without a login item.
func (c command) keepRecording(ctx context.Context) {
	for {
		_, _ = status.Record(c.dataDir)
		select {
		case <-ctx.Done():
			return
		case <-time.After(time.Hour):
		}
	}
}

// learnUnknown looks up how recorded jobs ran before they moved here. It needs
// a GitHub login.
func (c command) learnUnknown(repo string) {
	if l := c.record(); l != nil {
		c.learn(repo, l.Unknown(), nil)
	}
}

// learnMoved saves how jobs ran, before they move here.
func (c command) learnMoved(repo string, jobs []workflow.Job) {
	files := map[string]time.Time{}
	var moved []ledger.Moved
	for _, j := range jobs {
		files[j.File] = time.Time{}
		moved = append(moved, ledger.Moved{Workflow: j.File, ID: j.Name, Label: j.RunsOn})
	}
	c.learn(repo, files, moved)
}

// learn looks at each workflow's runs from before the given time.
func (c command) learn(repo string, files map[string]time.Time, moved []ledger.Moved) {
	if len(files) == 0 {
		return
	}
	c.printf("Looking up how long these jobs take on GitHub...")
	var before []ledger.Before
	for file, until := range files {
		jobs, err := github.PastJobs(c.gh, repo, file, until)
		if c.ctx.Err() != nil {
			return
		}
		if err != nil {
			c.printf("Couldn't look up the past runs of %s: %v", file, err)
			continue
		}
		before = append(before, summarise(file, jobs)...)
	}
	if _, err := ledger.Update(c.dataDir, func(l *ledger.Ledger) { l.Learn(before, moved) }); err != nil {
		c.printf("Couldn't update the job history: %v", err)
	}
}

// summarise takes the median for each job, given the newest first.
func summarise(file string, jobs []github.PastJob) []ledger.Before {
	took := map[string][]time.Duration{}
	var out []ledger.Before
	for _, j := range jobs {
		if took[j.Name] == nil {
			out = append(out, ledger.Before{Workflow: file, Name: j.Name, Label: j.Label})
		}
		took[j.Name] = append(took[j.Name], j.Took)
	}
	for i := range out {
		all := took[out[i].Name]
		slices.Sort(all)
		n := len(all)
		out[i].Runs, out[i].Median = n, (all[(n-1)/2]+all[n/2])/2
	}
	return out
}

func escapeXML(s string) string {
	var b strings.Builder
	_ = xml.EscapeText(&b, []byte(s))
	return b.String()
}

// recordPlist runs `runintosh record` at login and every hour.
func recordPlist(program, dataDir string) string {
	return `<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0">
<dict>
	<key>Label</key>
	<string>` + recordLabel + `</string>
	<key>ProgramArguments</key>
	<array>
		<string>` + escapeXML(program) + `</string>
		<string>record</string>
	</array>
	<key>EnvironmentVariables</key>
	<dict>
		<key>XDG_DATA_HOME</key>
		<string>` + escapeXML(filepath.Dir(dataDir)) + `</string>
	</dict>
	<key>RunAtLoad</key>
	<true/>
	<key>StartInterval</key>
	<integer>3600</integer>
	<key>ProcessType</key>
	<string>Background</string>
</dict>
</plist>
`
}

func (m thisMac) recordAgent() loginItem {
	return loginItem{label: recordLabel, marker: filepath.Join(m.dataDir, "record-jobs")}
}

func (m thisMac) RecordJobs(on bool) error {
	item := m.recordAgent()
	if !on {
		if !item.installed() {
			return nil
		}
		return item.remove()
	}
	program, err := os.Executable()
	if err != nil {
		return err
	}
	return item.install(recordPlist(stablePath(program), m.dataDir))
}

// stablePath swaps Homebrew's folder for one version, which an upgrade
// deletes, for its link in bin.
func stablePath(program string) string {
	for _, dir := range []string{"/Cellar/", "/Caskroom/"} {
		if prefix, _, ok := strings.Cut(program, dir); ok {
			link := filepath.Join(prefix, "bin", filepath.Base(program))
			if _, err := os.Stat(link); err == nil {
				return link
			}
		}
	}
	return program
}

// forgetJobs undoes everything the history added.
func (c command) forgetJobs() error {
	// The login item first, or it could write the history again.
	if err := c.mac.RecordJobs(false); err != nil {
		return fmt.Errorf("removing the login item that records jobs: %w", err)
	}
	if err := ledger.Remove(c.dataDir); err != nil {
		return errors.Join(errors.New("deleting the job history"), err)
	}
	return nil
}
