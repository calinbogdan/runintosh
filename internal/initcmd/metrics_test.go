package initcmd

import (
	"bytes"
	"os"
	"strings"
	"testing"

	"github.com/calinbogdan/runintosh/internal/config"
)

const secret = "Bearer s3cret"

var runnerAnswers = map[string]any{"What do you": []string{config.UseRunner}, "What kind": config.DevicePersonal}

func answering(more map[string]any) map[string]any {
	out := map[string]any{}
	for _, m := range []map[string]any{runnerAnswers, more} {
		for k, v := range m {
			out[k] = v
		}
	}
	return out
}

func headers(t *testing.T, path string) string {
	t.Helper()
	h, err := config.LoadHeaders(path)
	if err != nil {
		t.Fatal(err)
	}
	return h
}

func output(c command) string { return c.out.(*bytes.Buffer).String() }

// noSecret checks that the key is nowhere but its own private file.
func noSecret(t *testing.T, c command, path string) {
	t.Helper()
	data, _ := os.ReadFile(path)
	if strings.Contains(output(c), "s3cret") || strings.Contains(string(data), "s3cret") {
		t.Fatalf("the key leaked:\n%s\n%s", output(c), data)
	}
}

func TestMetricsAreOffByDefault(t *testing.T) {
	c, s, path := start(t, mini, runnerAnswers)
	if err := c.run([]string{"--config", path}); err != nil {
		t.Fatal(err)
	}
	if !s.wasAsked("Send metrics") || s.wasAsked("What is the metrics URL") || load(t, path).Metrics != nil || headers(t, path) != "" {
		t.Fatalf("asked %v", s.asked)
	}
}

func TestMetricsAnswersAreSavedAndKept(t *testing.T) {
	c, s, path := start(t, mini, answering(map[string]any{
		"Send metrics": true, "What is the metrics URL": "https://example.com/i/v1/metrics", "Which headers": "Authorization=" + secret,
	}))
	if err := c.run([]string{"--config", path}); err != nil {
		t.Fatal(err)
	}
	s.answers = map[string]any{}
	if err := c.run([]string{"--config", path}); err != nil {
		t.Fatal(err)
	}
	if got := load(t, path).Metrics; got == nil || got.Endpoint != "https://example.com/i/v1/metrics" {
		t.Fatalf("got %+v", got)
	}
	if headers(t, path) != "Authorization="+secret {
		t.Fatalf("headers %q", headers(t, path))
	}
	info, err := os.Stat(config.HeadersPath(path))
	if err != nil || info.Mode().Perm() != 0o600 {
		t.Fatalf("%v %v", info.Mode(), err)
	}
	for _, want := range []string{"repository", "workflow", "job", "runner", "Never branch or step names", "Jobs run as you, so they can read the key"} {
		if !strings.Contains(output(c), want) {
			t.Errorf("missing %q in:\n%s", want, output(c))
		}
	}
	noSecret(t, c, path)

	// Turning them off removes the key.
	s.answers = map[string]any{"Send metrics": false}
	if err := c.run([]string{"--config", path}); err != nil {
		t.Fatal(err)
	}
	if load(t, path).Metrics != nil || exists(config.HeadersPath(path)) {
		t.Fatal("metrics were kept")
	}
}

func TestSavedKeyIsNotSentToAnotherService(t *testing.T) {
	c, s, path := start(t, mini, answering(map[string]any{
		"Send metrics": true, "What is the metrics URL": "https://example.com/v1/metrics", "Which headers": "dd-api-key=s3cret",
	}))
	if err := c.run([]string{"--config", path}); err != nil {
		t.Fatal(err)
	}
	s.answers = map[string]any{"What is the metrics URL": "http://localhost:4318/v1/metrics"}
	if err := c.run([]string{"--config", path}); err != nil {
		t.Fatal(err)
	}
	if headers(t, path) != "" {
		t.Fatal("the key was kept for another service")
	}
	if !strings.Contains(output(c), "for another service, so they are removed") {
		t.Errorf("not said:\n%s", output(c))
	}
}

func TestMetricsWithoutQuestions(t *testing.T) {
	t.Setenv(headersVar, "dd-api-key=s3cret")
	c, _, path := start(t, mini, nil)
	args := []string{"--yes", "--config", path, "--use", "runner", "--device", "personal", "--repo", "me/app"}
	if err := c.run(append(args, "--metrics-endpoint", "http://collector.local:4318/v1/metrics")); err != nil {
		t.Fatal(err)
	}
	if load(t, path).Metrics == nil || headers(t, path) != "dd-api-key=s3cret" || !strings.Contains(output(c), "Warning: http") {
		t.Fatalf("got %+v:\n%s", load(t, path), output(c))
	}
	noSecret(t, c, path)

	// Without the variable or the flag, both stay as they are.
	os.Unsetenv(headersVar)
	if err := c.run([]string{"--yes", "--config", path, "--jobs", "2"}); err != nil {
		t.Fatal(err)
	}
	if load(t, path).Metrics == nil || headers(t, path) != "dd-api-key=s3cret" {
		t.Fatal("the saved answers were lost")
	}
	if err := c.run([]string{"--yes", "--config", path, "--metrics-endpoint", ""}); err != nil {
		t.Fatal(err)
	}
	if load(t, path).Metrics != nil || exists(config.HeadersPath(path)) {
		t.Fatal("metrics were kept")
	}
}

func TestLocalHTTPNeedsNoWarningOrKey(t *testing.T) {
	c, _, path := start(t, mini, nil)
	if err := c.run([]string{"--yes", "--config", path, "--use", "runner", "--device", "personal", "--repo", "me/app", "--metrics-endpoint", "http://127.0.0.1:4318/v1/metrics"}); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(output(c), "Warning: http") || exists(config.HeadersPath(path)) {
		t.Fatal(output(c))
	}
}

func TestMetricsAreRefused(t *testing.T) {
	runner := []string{"--yes", "--use", "runner", "--device", "personal", "--repo", "me/app"}
	url := []string{"--metrics-endpoint", "https://example.com/v1/metrics"}
	for name, tc := range map[string]struct {
		args    []string
		headers string
		want    string
	}{
		"no runner":   {append([]string{"--yes", "--use", "sandcastle", "--device", "personal"}, url...), "", "need a runner"},
		"in a VM":     {append(append(runner[:7:7], "--run-in", "linux-vm"), url...), "", "need a runner"},
		"bad URL":     {append(runner[:7:7], "--metrics-endpoint", "example.com:4318"), "", "http or https URL"},
		"bad headers": {append(runner[:7:7], url...), "s3cret", "name=value"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Setenv(headersVar, tc.headers)
			c, _, path := start(t, mini, nil)
			err := c.run(append(tc.args, "--config", path))
			if err == nil || !strings.Contains(err.Error(), tc.want) || strings.Contains(err.Error(), "s3cret") {
				t.Fatalf("got %v, want %q", err, tc.want)
			}
			notSaved(t, path)
		})
	}
}

func TestMetricsNotAskedWithoutADirectRunner(t *testing.T) {
	for name, answers := range map[string]map[string]any{
		"sandcastle": {"What do you": []string{config.UseSandcastle}, "What kind": config.DevicePersonal},
		"VM":         answering(map[string]any{"Where should": config.RunLinuxVM}),
	} {
		t.Run(name, func(t *testing.T) {
			c, s, path := start(t, mini, answers)
			if err := c.run([]string{"--config", path}); err != nil {
				t.Fatal(err)
			}
			if s.wasAsked("Send metrics") {
				t.Fatal("asked")
			}
		})
	}
}

func exists(path string) bool { _, err := os.Stat(path); return err == nil }

func TestTheSummaryHidesKeysInTheURL(t *testing.T) {
	c, _, path := start(t, mini, nil)
	if err := c.run([]string{"--yes", "--config", path, "--use", "runner", "--device", "personal", "--repo", "me/app", "--metrics-endpoint", "https://me:s3cret@example.com/v1/metrics?key=s3cret"}); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(output(c), "s3cret") || !strings.Contains(output(c), "https://example.com/v1/metrics") {
		t.Fatal(output(c))
	}
}

func TestHeadersAreIgnoredWhileMetricsAreOff(t *testing.T) {
	t.Setenv(headersVar, "s3cret")
	c, _, path := start(t, mini, nil)
	if err := c.run([]string{"--yes", "--config", path, "--use", "runner", "--device", "personal", "--repo", "me/app"}); err != nil {
		t.Fatal(err)
	}
	if exists(config.HeadersPath(path)) {
		t.Fatal("a key was saved")
	}
}
