package status

import (
	"testing"
	"time"
)

func TestCPUCountersAdvance(t *testing.T) {
	before, ok := cpuTicks()
	time.Sleep(100 * time.Millisecond)
	after, ok2 := cpuTicks()
	if !ok || !ok2 || before == after {
		t.Fatalf("got %v %v, %v %v", before, ok, after, ok2)
	}
}
