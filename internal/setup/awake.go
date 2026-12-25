package setup

import "path/filepath"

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

func (m thisMac) awake() loginItem {
	return loginItem{label: awakeLabel, marker: filepath.Join(m.dataDir, "keep-awake")}
}

func (m thisMac) KeepsAwake() bool { return m.awake().installed() }

func (m thisMac) KeepAwake(on bool) error {
	if on {
		return m.awake().install(awakePlist)
	}
	return m.awake().remove()
}
