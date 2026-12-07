package planmode

import "testing"

// Plan mode is a phase, not a mode: it ends when a plan is approved, and a
// resumed session that already approved one must not start planning again.
func TestActiveEndsAtApproval(t *testing.T) {
	if !Active(true, false) {
		t.Error("plan mode was inactive before an approval")
	}
	if Active(true, true) {
		t.Error("plan mode stayed active after an approval")
	}
	if Active(false, false) {
		t.Error("plan mode was active while switched off")
	}
}
