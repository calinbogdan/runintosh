package setup

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"time"
)

// loginItem is a LaunchAgent of our own.
type loginItem struct {
	label string
	// marker is a file saying that this data folder owns the login item, so that
	// a copy of runintosh pointed at another folder, as in tests, leaves it alone.
	marker string
}

func (i loginItem) installed() bool {
	_, err := os.Stat(i.marker)
	return err == nil
}

func (i loginItem) plist() (string, error) {
	home, err := os.UserHomeDir()
	return filepath.Join(home, "Library", "LaunchAgents", i.label+".plist"), err
}

func (i loginItem) stop() {
	// Not loaded is fine: the point is that it is not running afterwards.
	_ = exec.Command("/bin/launchctl", "bootout", domain()+"/"+i.label).Run()
}

func domain() string { return "gui/" + strconv.Itoa(os.Getuid()) }

// install starts the login item, or leaves it alone if it is already the same.
func (i loginItem) install(content string) error {
	plist, err := i.plist()
	if err != nil {
		return err
	}
	if old, err := os.ReadFile(plist); err == nil && string(old) == content && i.installed() {
		return nil
	}
	i.stop()
	if err := os.MkdirAll(filepath.Dir(i.marker), 0o700); err != nil {
		return err
	}
	if err := os.WriteFile(i.marker, nil, 0o600); err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(plist), 0o755); err != nil {
		return err
	}
	if err := os.WriteFile(plist, []byte(content), 0o644); err != nil {
		return err
	}
	// launchd can refuse for a moment while the one just stopped is still ending.
	for attempt := 1; ; attempt++ {
		out, err := exec.Command("/bin/launchctl", "bootstrap", domain(), plist).CombinedOutput()
		if err == nil {
			return nil
		}
		if attempt == 5 {
			return fmt.Errorf("%w: %s", err, out)
		}
		time.Sleep(time.Second)
	}
}

func (i loginItem) remove() error {
	plist, err := i.plist()
	if err != nil {
		return err
	}
	i.stop()
	if err := os.Remove(plist); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	return os.Remove(i.marker)
}
