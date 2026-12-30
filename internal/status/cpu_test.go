package status

import (
	"testing"
	"time"
)

func TestCPUCountersAdvance(t *testing.T) {
	before, ok := cpuTicks()
	after, ok2 := before, ok
	// macOS caches the counters for up to about a second.
	for deadline := time.Now().Add(5 * time.Second); ok && ok2 && after == before && time.Now().Before(deadline); {
		time.Sleep(100 * time.Millisecond)
		after, ok2 = cpuTicks()
	}
	if !ok || !ok2 || before == after {
		t.Fatalf("got %v %v, %v %v", before, ok, after, ok2)
	}
}
