//go:build windows

package clips

import "testing"

func TestProcCostSelf(t *testing.T) {
	cpu, mem, ok := procCost(selfPID())
	if !ok || mem == 0 {
		t.Fatalf("own process: cpu %d mem %d ok %v", cpu, mem, ok)
	}
	t.Logf("this test: %d MB", mem>>20)
}
