package setup

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/calinbogdan/runintosh/internal/prompt"
)

func savedFile(t *testing.T, content string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "runintosh", "config.json")
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestResetDeletesEvenADamagedConfig(t *testing.T) {
	path := savedFile(t, "{not json")
	c := start(t, nil, map[string]any{"Delete": true})
	if err := c.reset([]string{"--config", path}); err != nil {
		t.Fatal(err)
	}
	if exists(filepath.Dir(path)) {
		t.Fatal("the config was kept")
	}
	if err := c.reset([]string{"--config", path}); err != nil {
		t.Fatalf("second reset: %v", err)
	}
}

func TestResetKeepsOtherFiles(t *testing.T) {
	path := savedFile(t, "{}")
	other := filepath.Join(filepath.Dir(path), "notes.txt")
	if err := os.WriteFile(other, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	c := start(t, nil, nil)
	if err := c.reset([]string{"--yes", "--config", path}); err != nil {
		t.Fatal(err)
	}
	if exists(path) {
		t.Fatal("the config was kept")
	}
	if _, err := os.Stat(other); err != nil {
		t.Fatal(err)
	}
}

func TestResetNeedsConfirmation(t *testing.T) {
	for name, answers := range map[string]map[string]any{
		"default is no": nil,
		"ctrl-c":        {"Delete": prompt.ErrAborted},
	} {
		t.Run(name, func(t *testing.T) {
			path := savedFile(t, "{}")
			c := start(t, nil, answers)
			if err := c.reset([]string{"--config", path}); !errors.Is(err, ErrCancelled) {
				t.Fatalf("got %v", err)
			}
			if _, err := os.Stat(path); err != nil {
				t.Fatal(err)
			}
		})
	}
	path := savedFile(t, "{}")
	c := start(t, nil, nil)
	c.isTTY = func() bool { return false }
	if err := c.reset([]string{"--config", path}); err == nil || !strings.Contains(err.Error(), "--yes") {
		t.Fatalf("got %v", err)
	}
}
