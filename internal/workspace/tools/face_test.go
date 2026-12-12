package tools

import (
	"strings"
	"testing"

	"auth/internal/core/agent"
)

// The two role faces are hand-written lists of names in another package. A tool
// that is renamed, or a face that gains a typo, produces no error anywhere: the
// face simply narrows and the role quietly loses a capability while still being
// told by its prompt that it has it.
//
// This is the assertion that makes the faces fail-closed at review time. It
// belongs here rather than beside the constants because only this package knows
// every real name.
func TestRoleFacesNameOnlyRealTools(t *testing.T) {
	for _, face := range []struct {
		name  string
		tools []string
	}{
		{"leader", agent.LeaderTools()},
		{"staff", agent.StaffTools()},
	} {
		if err := ValidateFace(Face{Tools: face.tools}); err != nil {
			t.Errorf("%s face is not buildable: %v", face.name, err)
		}
	}
}

// A member must not be able to delegate: one member delegates once, and a member
// that could delegate again is how a team recurses into itself.
func TestStaffFaceCannotDelegate(t *testing.T) {
	for _, name := range agent.StaffTools() {
		if name == "subagent" {
			t.Fatal("the staff face can delegate; a member must not")
		}
	}
}

// The other two documented exclusions, locked for the same reason: a member that
// could ask the reader a question would hang the parent turn waiting for an
// answer nobody is there to give, and a member's plan belongs to the lead.
func TestStaffFaceHasNoQuestionsAndNoPlan(t *testing.T) {
	withheld := map[string]string{
		"question":  "a member runs unattended, so a question has nobody to answer it",
		"todowrite": "the plan panel belongs to the lead",
	}

	for _, name := range agent.StaffTools() {
		if reason, bad := withheld[name]; bad {
			t.Errorf("the staff face offers %q: %s", name, reason)
		}
	}
}

// The two faces overlap where they must: a lead investigates before delegating,
// and a member does the same work. shell is deliberately on both lists because
// pretending a lead cannot run a command would be a lie.
func TestTheFacesOverlapWhereTheDesignSaysTheyDo(t *testing.T) {
	staff := make(map[string]struct{}, len(agent.StaffTools()))
	for _, name := range agent.StaffTools() {
		staff[name] = struct{}{}
	}

	for _, shared := range []string{"read", "glob", "grep", "list", "shell", "skill", "webfetch"} {
		if _, ok := staff[shared]; !ok {
			t.Errorf("%q is missing from the staff face, so a member cannot do the work the lead investigates", shared)
		}
	}
}

// The leadership face is defined by not having the file-writing tools: the lead's
// only route to a change is to delegate it.
func TestLeaderFaceCannotWriteFiles(t *testing.T) {
	forbidden := map[string]struct{}{
		"write": {}, "edit": {}, "apply_patch": {},
		"mkdir": {}, "mv": {}, "rm": {}, "rmdir": {}, "touch": {},
	}
	for _, name := range agent.LeaderTools() {
		if _, bad := forbidden[name]; bad {
			t.Errorf("the leader face offers %q; a lead must delegate writes", name)
		}
	}
}

// A typo is an error that names the offender, not a silently narrower face.
func TestValidateFaceRejectsAnUnknownName(t *testing.T) {
	err := ValidateFace(Face{Tools: []string{"read", "reed"}})
	if err == nil {
		t.Fatal("a misspelled tool name was accepted")
	}
	if !strings.Contains(err.Error(), `"reed"`) {
		t.Errorf("the error does not name the unknown tool: %v", err)
	}
	if !strings.Contains(err.Error(), "read") {
		t.Errorf("the error does not list what is available: %v", err)
	}
}

// The two zero values mean different things: nil is every tool, and an empty
// slice is none. Neither has a name to check.
func TestValidateFaceAcceptsBothEmptyFaces(t *testing.T) {
	if err := ValidateFace(Face{}); err != nil {
		t.Errorf("an unrestricted face was rejected: %v", err)
	}
	if err := ValidateFace(Face{Tools: []string{}}); err != nil {
		t.Errorf("a face offering nothing was rejected: %v", err)
	}
}

// Every name this build can offer is stable and sorted, so the error text and any
// future config surface read the same way twice.
func TestKnownToolNamesCoversTheFileTools(t *testing.T) {
	known := strings.Join(KnownToolNames(), " ")
	for _, want := range []string{"read", "write", "edit", "apply_patch", "shell", "todowrite", "subagent", "canvas_show"} {
		if !strings.Contains(known, want) {
			t.Errorf("KnownToolNames is missing %q: %s", want, known)
		}
	}
}
