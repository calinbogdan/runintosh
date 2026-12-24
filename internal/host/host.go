// Package host reports the facts about this Mac that limit what can be set up.
package host

import (
	"fmt"
	"os/exec"
	"runtime"
	"strconv"
	"strings"
)

// Info describes a Mac.
type Info struct {
	MacOSMajor  int
	Arch        string // GOARCH: "arm64" or "amd64"
	CPUs        int
	MemoryGB    int
	FileVaultOn bool
	// Virtualization is false on Macs that are themselves VMs, such as GitHub-hosted runners.
	Virtualization bool
}

// Detect reads the current Mac's details.
func Detect() (Info, error) {
	if runtime.GOOS != "darwin" {
		return Info{}, fmt.Errorf("runintosh only runs on macOS")
	}
	version, err := output("sw_vers", "-productVersion")
	if err != nil {
		return Info{}, err
	}
	major, err := strconv.Atoi(strings.SplitN(version, ".", 2)[0])
	if err != nil {
		return Info{}, fmt.Errorf("unexpected macOS version %q", version)
	}
	mem, err := output("sysctl", "-n", "hw.memsize")
	if err != nil {
		return Info{}, err
	}
	bytes, err := strconv.ParseInt(mem, 10, 64)
	if err != nil {
		return Info{}, fmt.Errorf("unexpected memory size %q", mem)
	}
	// FileVault status only drives a warning, so failing to read it is not fatal.
	fileVault, _ := output("fdesetup", "status")
	// Some Macs lack this setting, such as GitHub's macOS 15 runners. That also
	// means no virtualization, so it must not stop init.
	virtualization, _ := output("sysctl", "-n", "kern.hv_support")
	return Info{
		Virtualization: virtualization == "1",
		MacOSMajor:     major,
		Arch:           runtime.GOARCH,
		CPUs:           runtime.NumCPU(),
		MemoryGB:       int(bytes >> 30),
		FileVaultOn:    strings.Contains(fileVault, "FileVault is On"),
	}, nil
}

// VMUnsupported explains why this Mac cannot run Apple's container tool, or
// returns "" if it can.
func (i Info) VMUnsupported() string {
	switch {
	case i.Arch != "arm64":
		return "a Linux VM needs a Mac with Apple silicon"
	case i.MacOSMajor < 26:
		return fmt.Sprintf("a Linux VM needs macOS 26 or later; this Mac has macOS %d", i.MacOSMajor)
	case !i.Virtualization:
		return "a Linux VM needs hardware virtualization, which this Mac doesn't offer; it may be a VM itself"
	}
	return ""
}

// MaxVMMemoryGB is the most a VM may use, keeping 4 GB back for macOS.
func (i Info) MaxVMMemoryGB() int { return i.MemoryGB - 4 }

func output(name string, args ...string) (string, error) {
	out, err := exec.Command(name, args...).Output()
	if err != nil {
		return "", fmt.Errorf("running %s %s: %w", name, strings.Join(args, " "), err)
	}
	return strings.TrimSpace(string(out)), nil
}
