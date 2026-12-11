package checkpoint_test

import (
	"os"
	"testing"
)

// TestCheckpointProbe fails always, so the runner executes it in the initial
// run and in every retry. On each execution it records whether the JUnit
// report already exists, proving the runner persists the report between runs.
func TestCheckpointProbe(t *testing.T) {
	probeOut := os.Getenv("PROBE_OUTPUT_PATH")
	reportPath := os.Getenv("PROBE_REPORT_PATH")
	if probeOut == "" || reportPath == "" {
		t.Skip("probe not configured")
	}
	f, err := os.OpenFile(probeOut, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0644)
	if err != nil {
		t.Fatalf("probe: %v", err)
	}
	defer f.Close()
	if _, statErr := os.Stat(reportPath); statErr == nil {
		f.WriteString("exists\n")
	} else {
		f.WriteString("missing\n")
	}
	t.Fail()
}
