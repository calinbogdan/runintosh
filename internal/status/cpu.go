package status

import (
	"sync"

	"github.com/ebitengine/purego"
)

// idleTicks is where CPU_STATE_IDLE sits among user, system, idle and nice.
const idleTicks = 2

// hostStatistics loads the call once. Releases are built without cgo, and macOS
// offers these counters through no tool or sysctl.
var hostStatistics = sync.OnceValue(func() func() ([4]uint32, bool) {
	lib, err := purego.Dlopen("/usr/lib/libSystem.B.dylib", purego.RTLD_NOW|purego.RTLD_GLOBAL)
	if err != nil {
		return nil
	}
	var self func() uint32
	var statistics func(host uint32, flavor int32, info *[4]uint32, count *uint32) int32
	purego.RegisterLibFunc(&self, lib, "mach_host_self")
	purego.RegisterLibFunc(&statistics, lib, "host_statistics")
	host := self() // each call would leak a port
	return func() (ticks [4]uint32, ok bool) {
		const cpuLoadInfo = 3 // HOST_CPU_LOAD_INFO
		count := uint32(len(ticks))
		return ticks, statistics(host, cpuLoadInfo, &ticks, &count) == 0
	}
})

// cpuTicks counts the time all cores have spent in each state since startup.
func cpuTicks() ([4]uint32, bool) {
	read := hostStatistics()
	if read == nil {
		return [4]uint32{}, false
	}
	return read()
}
