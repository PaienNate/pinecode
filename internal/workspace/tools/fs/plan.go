package fs

import (
	"fmt"

	"auth/internal/workspace/tooling"
)

// CheckWritable refuses a working-tree write while plan mode is active.
//
// The refusal is what makes plan mode mean something: a model that could edit
// the tree while planning would be implementing, and the plan would be written
// after the fact. `local://` stays open because the plan itself has to live
// somewhere.
func CheckWritable(path string, env *tooling.Env) error {
	if env == nil || !env.PlanMode {
		return nil
	}
	if IsLocal(path) {
		return nil
	}
	return fmt.Errorf("%s: plan mode is active, so the working tree is read-only; write the plan under local:// (or approve it to restore write access)", path)
}
