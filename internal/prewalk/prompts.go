package prewalk

// The two pieces of steering a hand-off injects.
//
// Both are model-facing, so they are English like the rest of the prompt
// surface. They are short on purpose: the nudge rides in front of every request
// while the hand-off is pending, and the checklist lands in a context the cheap
// model now owns.

// planNudge is injected while a hand-off is pending. It asks for the plan the
// hand-off is waiting on, and for the todo list that opens the gate.
//
// "Checkpoint, not final answer" is the part that matters: a model told to
// write a plan will otherwise stop and wait, which wastes the turn the hand-off
// was supposed to save.
const planNudge = `STOP: In your NEXT reply, before further exploration, write a complete plan. Enough is known; do not defer it.

The plan is the reference for everything after it, so make it explicit:
- The remaining steps in execution order, with the exact files, symbols, commands and checks.
- Risks and edge cases, each with the command that would prove it landed.
- What is already done, briefly, so it is not repeated.

Then, in the same reply and only after the plan, record it with the todo tool: 5-9 items, one per meaningful step, each a concrete target plus its verification. Code-changing or code-verifying steps only; leave out reporting, bookkeeping and cleanup ceremony.

Checkpoint, not final answer: after the todo list, continue the task. Do not stop on the plan alone.`

// checklist is injected once the hand-off has fired, into the target's context.
//
// It exists because the expensive model leaves: nothing reviews the cheap one
// afterwards, so the three failures a weaker model is most prone to are spelled
// out where it will read them.
const checklist = `You have taken over this task from the model that planned it. Before you claim the task complete, verify all three:

- Consistency: if a pattern, signature or check changed in one place, grep every other call site or duplicate copy that needs the identical change. A fix at only some matching sites fails.
- Scope: if the diff exceeds the minimal change that resolves the issue, confirm behavior outside the reported issue is unchanged. Prefer the smallest correct diff over a broader rewrite.
- Verification: run the full test module or file the issue belongs to, not only the test you expect to flip. A change that breaks a sibling test fails.

Do not claim the task complete until all three checks are done.`
