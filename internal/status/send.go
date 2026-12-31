package status

import (
	"bytes"
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"time"

	"go.opentelemetry.io/otel/exporters/otlp/otlpmetric/otlpmetrichttp"
	"go.opentelemetry.io/otel/sdk/metric/metricdata"
)

const (
	logFile  = "metrics.log"
	logLimit = 32 << 10
)

// sender exports readings, and says why that failed without repeating anything
// the service wrote or the URL: either could hold the key.
type sender struct {
	exp  *otlpmetrichttp.Exporter
	last *asGiven
}

var rejected = regexp.MustCompile(`\((\d+) metric data points rejected\)`)

func (s sender) send(ctx context.Context, readings *metricdata.ResourceMetrics) error {
	s.last.status, s.last.err = 0, nil
	err := s.exp.Export(ctx, readings)
	if err == nil {
		return nil
	}
	status, cause := s.last.status, s.last.err
	switch {
	case status/100 == 2:
		all := rejected.FindAllStringSubmatch(err.Error(), -1)
		if len(all) == 0 {
			return errors.New("the service's reply couldn't be read")
		}
		// With none rejected it is only a warning.
		if n := all[len(all)-1][1]; n != "0" {
			return fmt.Errorf("the service accepted the request but rejected %s readings", n)
		}
		return nil
	case status != 0:
		hint := ""
		switch {
		case status == http.StatusUnauthorized || status == http.StatusForbidden:
			hint = "; check the headers"
		case status == http.StatusNotFound:
			hint = "; check the URL"
		case status/100 == 3:
			hint = "; redirects aren't followed, so use the final URL"
		}
		return fmt.Errorf("the service answered %d %s%s", status, http.StatusText(status), hint)
	}
	var timeout net.Error
	var network *net.OpError
	var certificate *tls.CertificateVerificationError
	var notTLS tls.RecordHeaderError
	switch {
	case errors.Is(cause, context.Canceled), errors.As(cause, &timeout) && timeout.Timeout():
		return errors.New("the service didn't answer in time")
	case errors.As(cause, &certificate):
		return fmt.Errorf("the service's certificate isn't trusted: %w", certificate)
	case errors.As(cause, &network):
		return fmt.Errorf("couldn't reach the service: %w", network)
	case errors.As(cause, &notTLS):
		return errors.New("the service doesn't answer with https")
	}
	return errors.New("the connection to the service failed")
}

// SendTest sends one reading of this Mac, and returns the name it was sent
// under. ctx limits how long it may take, retries included.
func SendTest(ctx context.Context, endpoint string, headers map[string]string, dataDir, version string) (host string, err error) {
	s, err := newExporter(ctx, endpoint, headers)
	if err != nil {
		return "", err
	}
	host = localName(ctx)
	// The whole Mac only. A new collector would take every job in the logs for
	// newly finished; CPU needs two readings.
	sample := Snapshot{At: time.Now(), Mac: macUsage(ctx, nil, runtime.NumCPU(), dataDir), load: noLoad()}
	sample.Mac.CPU = unknown
	return host, s.send(ctx, readings(identity(ctx, dataDir, version, host), []Snapshot{sample}))
}

// LogPath is the file that says when sending started to fail and recovered.
func LogPath(dataDir string) string { return filepath.Join(dataDir, logFile) }

type failureLog struct {
	path    string
	failing bool
}

// newLog carries on from the last line, so that a restart is not a new failure.
func newLog(dataDir string) *failureLog {
	l := &failureLog{path: LogPath(dataDir)}
	data, _ := os.ReadFile(l.path)
	lines := strings.Split(strings.TrimSpace(string(data)), "\n")
	l.failing = strings.Contains(lines[len(lines)-1], " sending failed: ")
	return l
}

// note writes a line when sending starts to fail or works again. The log is a
// help only, so a problem writing it is ignored.
func (l *failureLog) note(err error) {
	if (err != nil) == l.failing {
		return
	}
	l.failing = err != nil
	what := "sending works again"
	if err != nil {
		what = "sending failed: " + err.Error()
	}
	data, _ := os.ReadFile(l.path)
	data = fmt.Appendf(data, "%s %s\n", time.Now().Format(time.RFC3339), what)
	if len(data) > logLimit {
		data = data[len(data)-logLimit/2:]
		data = data[bytes.IndexByte(data, '\n')+1:]
	}
	if os.MkdirAll(filepath.Dir(l.path), 0o700) == nil {
		_ = os.WriteFile(l.path, data, 0o600)
	}
}

// watchProgram returns whether another program has taken the place of the one
// at path, by `runintosh update` or a Homebrew upgrade. While it is missing or
// can't be read, part way through either, the answer is no.
func watchProgram(path string) func() bool {
	first, err := os.Stat(path)
	if err != nil {
		return func() bool { return false }
	}
	return func() bool {
		now, err := os.Stat(path)
		return err == nil && now.Mode().IsRegular() && now.Mode()&0o111 != 0 && !os.SameFile(first, now)
	}
}
