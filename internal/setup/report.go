package setup

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"

	"github.com/calinbogdan/runintosh/internal/config"
	"github.com/calinbogdan/runintosh/internal/runner"
	"github.com/calinbogdan/runintosh/internal/status"
)

const reportLabel = "com.runintosh.report"

func sendsMetrics(cfg config.Config) bool { return cfg.Metrics != nil && cfg.RunnerHere() }

// setUpReporter starts the reporter afresh, so that changed answers apply, or
// removes it and its key. Metrics never block jobs, so what goes wrong here is
// a warning, and the only error is being interrupted.
func (c command) setUpReporter(cfg config.Config, path string) error {
	if !sendsMetrics(cfg) {
		if err := errors.Join(config.SaveHeaders(path, ""), c.stopReporting()); err != nil {
			c.printf("Warning: couldn't turn metrics off: %v", err)
		}
		return nil
	}
	// The login item runs from another folder.
	abs, err := filepath.Abs(path)
	if err == nil {
		err = c.mac.Report(abs)
	}
	if err != nil {
		c.printf("Warning: couldn't add the login item that sends metrics: %v", err)
	} else {
		c.printf("✓ Sending metrics to %s every minute", config.Redacted(cfg.Metrics.Endpoint))
	}
	c.testReading(cfg.Metrics.Endpoint, path)
	return c.ctx.Err()
}

// testReading tells the user now if the endpoint or the key is wrong.
func (c command) testReading(endpoint, path string) {
	ctx, cancel := context.WithTimeout(c.ctx, c.testWait)
	defer cancel()
	saved, err := config.LoadHeaders(path)
	var headers map[string]string
	if err == nil {
		headers, err = config.ParseHeaders(saved)
	}
	var host string
	if err == nil {
		host, err = status.SendTest(ctx, endpoint, headers, c.dataDir, c.version)
	}
	switch {
	case c.ctx.Err() != nil:
		return
	case err != nil:
		c.printf("Warning: the test reading failed: %v.", err)
		c.printf("To change the URL or the headers, run: runintosh telemetry. Jobs aren't affected.")
	default:
		c.printf("✓ Sent a test reading. Now check your tool for runintosh.mac.memory.limit with host.name %q.", host)
		c.printf("  A success reply doesn't prove it arrived: some services give one even for a wrong key.")
	}
	c.printf("If sending fails later, the reason is logged in %s", status.LogPath(c.dataDir))
}

// Telemetry applies the saved metrics choices, and nothing else.
func Telemetry(ctx context.Context, path, version string, out io.Writer) error {
	c, err := newCommand(ctx, out)
	if err != nil {
		return err
	}
	c.version = version
	return c.telemetry(path)
}

func (c command) telemetry(path string) error {
	cfg, err := config.Load(path)
	if err != nil {
		return err
	}
	runners, err := runner.LoadAll(c.dataDir)
	if err != nil {
		return err
	}
	if sendsMetrics(cfg) && len(runners) == 0 {
		c.printf("Saved. This Mac has no runner yet, so sending starts when you set it up: runintosh setup")
		return nil
	}
	if !sendsMetrics(cfg) {
		c.printf("Metrics are off.")
	}
	return c.setUpReporter(cfg, path)
}

func (c command) stopReporting() error {
	if !c.mac.Reporting() {
		return nil
	}
	if err := c.mac.Report(""); err != nil {
		return fmt.Errorf("removing the login item that sends metrics: %w", err)
	}
	c.printf("✓ Stopped sending metrics")
	return nil
}

// reportPlist runs `runintosh report` at login, and again if it ends with an
// error. It ends without one only when metrics are off.
func reportPlist(program, configPath, dataDir string) string {
	return `<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0">
<dict>
	<key>Label</key>
	<string>` + reportLabel + `</string>
	<key>ProgramArguments</key>
	<array>
		<string>` + escapeXML(program) + `</string>
		<string>report</string>
		<string>--config</string>
		<string>` + escapeXML(configPath) + `</string>
	</array>
	<key>EnvironmentVariables</key>
	<dict>
		<key>XDG_DATA_HOME</key>
		<string>` + escapeXML(filepath.Dir(dataDir)) + `</string>
	</dict>
	<key>RunAtLoad</key>
	<true/>
	<key>KeepAlive</key>
	<dict>
		<key>SuccessfulExit</key>
		<false/>
	</dict>
</dict>
</plist>
`
}

func (m thisMac) reportAgent() loginItem {
	return loginItem{label: reportLabel, marker: filepath.Join(m.dataDir, "report-metrics")}
}

func (m thisMac) Reporting() bool { return m.reportAgent().installed() }

func (m thisMac) Report(configPath string) error {
	item := m.reportAgent()
	// Removed first even to start it again: it reads its choices only at start.
	if item.installed() {
		if err := item.remove(); err != nil {
			return err
		}
	}
	if configPath == "" {
		return nil
	}
	program, err := os.Executable()
	if err != nil {
		return err
	}
	return item.install(reportPlist(stablePath(program), configPath, m.dataDir))
}
