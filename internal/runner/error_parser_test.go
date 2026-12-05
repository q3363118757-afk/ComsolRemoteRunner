package runner

import (
	"strings"
	"testing"
)

func TestExtractErrorSummary(t *testing.T) {
	sampleLog := `
COMSOL Multiphysics 6.3.0.290
Time 0.0012: Nonlinear solver iteration 25
Error: Failed to find a solution for all parameters,
 - Feature: Time-Dependent Solver 1 (sol1/t1)
 - Detail: Repeated error test failures. May have reached a singularity.
Last time step is not converged.
`
	summary := ExtractErrorSummary(sampleLog, "", 1)
	if !strings.Contains(summary, "未收敛") {
		t.Errorf("expected non-convergence label in summary, got:\n%s", summary)
	}
	if !strings.Contains(summary, "Failed to find a solution") {
		t.Errorf("expected key error line in summary, got:\n%s", summary)
	}
}

func TestSplitShellArgs(t *testing.T) {
	got := splitShellArgs(`-pname "T0,v_in" -plist "300[K], 2.5[m/s]" -stoptime 3600`)
	want := []string{"-pname", "T0,v_in", "-plist", "300[K], 2.5[m/s]", "-stoptime", "3600"}
	if len(got) != len(want) {
		t.Fatalf("len=%d, want %d: %#v", len(got), len(want), got)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("arg[%d]=%q, want %q", i, got[i], want[i])
		}
	}
}
