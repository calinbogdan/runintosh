package initcmd

import (
	"errors"
	"strings"
	"testing"

	"github.com/calinbogdan/runintosh/internal/config"
	"github.com/calinbogdan/runintosh/internal/prompt"
)

// withRunner saves choices for a runner without metrics.
func withRunner(t *testing.T) (c command, s *script, path string, applied *int, run func() error) {
	t.Helper()
	c, s, path = start(t, mini, runnerAnswers)
	if err := c.run([]string{"--config", path}); err != nil {
		t.Fatal(err)
	}
	s.asked, applied = nil, new(int)
	return c, s, path, applied, func() error {
		return c.telemetry([]string{"--config", path}, func(got string) error {
			if got != path {
				t.Errorf("applied %q", got)
			}
			*applied++
			return nil
		})
	}
}

func TestTelemetryChangesOnlyMetrics(t *testing.T) {
	c, s, path, applied, run := withRunner(t)
	before := load(t, path)
	s.answers = map[string]any{"What is the metrics URL": "https://example.com/v1/metrics?key=s3cret", "Which headers": "Authorization=" + secret}
	if err := run(); err != nil {
		t.Fatal(err)
	}
	after := load(t, path)
	if after.Metrics == nil || headers(t, path) != "Authorization="+secret || *applied != 1 {
		t.Fatalf("got %+v, applied %d times", after.Metrics, *applied)
	}
	after.Metrics = nil
	if after.Runner == nil || *after.Runner != *before.Runner || after.Device != before.Device || after.KeepAwake != before.KeepAwake {
		t.Fatalf("got %+v, want %+v", after, before)
	}
	if s.wasAsked("What do you") || s.wasAsked("Which GitHub") {
		t.Fatalf("asked %v", s.asked)
	}
	if out := output(c); strings.Contains(out, "s3cret") || !strings.Contains(out, "they can read the key") {
		t.Fatal(out)
	}

	// Off removes the key, and still has to be applied.
	s.answers = map[string]any{"Send metrics": false}
	if err := run(); err != nil {
		t.Fatal(err)
	}
	if load(t, path).Metrics != nil || exists(config.HeadersPath(path)) || *applied != 2 {
		t.Fatal("metrics were kept")
	}
}

func TestTelemetryBackingOutSavesNothing(t *testing.T) {
	for question, answer := range map[string]any{"Which headers": prompt.ErrAborted, "Save and start": false} {
		_, s, path, applied, run := withRunner(t)
		s.answers = map[string]any{"What is the metrics URL": "https://example.com/v1/metrics", question: answer}
		if err := run(); !errors.Is(err, ErrCancelled) {
			t.Fatalf("%s: got %v", question, err)
		}
		if load(t, path).Metrics != nil || *applied != 0 {
			t.Fatalf("%s: saved or applied", question)
		}
	}
}

func TestTelemetryNeedsARunner(t *testing.T) {
	c, s, path := start(t, mini, map[string]any{"What do you": []string{config.UseSandcastle}, "What kind": config.DevicePersonal})
	run := func() error {
		return c.telemetry([]string{"--config", path}, func(string) error { t.Fatal("applied"); return nil })
	}
	if err := run(); err == nil || !strings.Contains(err.Error(), "runintosh init") {
		t.Fatalf("without choices: %v", err)
	}
	if err := c.run([]string{"--config", path}); err != nil {
		t.Fatal(err)
	}
	s.asked = nil
	if err := run(); !errors.Is(err, config.ErrMetricsNeedRunner) || len(s.asked) != 0 {
		t.Fatalf("got %v, asked %v", err, s.asked)
	}
}
