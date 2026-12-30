package setup

import (
	"fmt"
	"os"
	"path/filepath"

	"github.com/calinbogdan/runintosh/internal/config"
)

const reportLabel = "com.runintosh.report"

func sendsMetrics(cfg config.Config) bool { return cfg.Metrics != nil && cfg.RunnerHere() }

// setUpReporter starts the reporter afresh, so that changed answers apply, or
// removes it and its key.
func (c command) setUpReporter(cfg config.Config, path string) error {
	if !sendsMetrics(cfg) {
		if err := config.SaveHeaders(path, ""); err != nil {
			return err
		}
		return c.stopReporting()
	}
	// The login item runs from another folder.
	abs, err := filepath.Abs(path)
	if err != nil {
		return err
	}
	if err := c.mac.Report(abs); err != nil {
		return fmt.Errorf("adding the login item that sends metrics: %w", err)
	}
	c.printf("✓ Sending metrics to %s every minute", cfg.Metrics.Endpoint)
	return nil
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

// reportPlist runs `runintosh report` at login, and again if it ends.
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
	<true/>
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
