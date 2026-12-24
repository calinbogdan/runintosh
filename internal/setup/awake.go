package setup

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
)

const awakeLabel = "com.runintosh.keepawake"

// awakePlist runs Apple's caffeinate at login. Unlike pmset, it needs no
// administrator password and leaves the Mac's settings alone. With -s it only
// works on mains power, so a laptop's battery is safe.
const awakePlist = `<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0">
<dict>
	<key>Label</key>
	<string>` + awakeLabel + `</string>
	<key>ProgramArguments</key>
	<array>
		<string>/usr/bin/caffeinate</string>
		<string>-s</string>
	</array>
	<key>RunAtLoad</key>
	<true/>
	<key>KeepAlive</key>
	<true/>
</dict>
</plist>
`

// The marker says that this data folder owns the login item, so that a copy of
// runintosh pointed at another folder, as in tests, leaves it alone.
func (m thisMac) awakeMarker() string { return filepath.Join(m.dataDir, "keep-awake") }

func (m thisMac) KeepsAwake() bool {
	_, err := os.Stat(m.awakeMarker())
	return err == nil
}

func (m thisMac) KeepAwake(on bool) error {
	home, err := os.UserHomeDir()
	if err != nil {
		return err
	}
	plist := filepath.Join(home, "Library", "LaunchAgents", awakeLabel+".plist")
	domain := "gui/" + strconv.Itoa(os.Getuid())
	// Not loaded is fine: the point is that it is not running afterwards.
	_ = exec.Command("/bin/launchctl", "bootout", domain+"/"+awakeLabel).Run()
	if !on {
		if err := os.Remove(plist); err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
		return os.Remove(m.awakeMarker())
	}
	if err := os.MkdirAll(m.dataDir, 0o700); err != nil {
		return err
	}
	if err := os.WriteFile(m.awakeMarker(), nil, 0o600); err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(plist), 0o755); err != nil {
		return err
	}
	if err := os.WriteFile(plist, []byte(awakePlist), 0o644); err != nil {
		return err
	}
	if out, err := exec.Command("/bin/launchctl", "bootstrap", domain, plist).CombinedOutput(); err != nil {
		return fmt.Errorf("%w: %s", err, out)
	}
	return nil
}
