package prewalk

import "strings"

// Route is where a task's expensive reasoning belongs. It is not a difficulty
// rating: a large but mechanical task is `direct`, and a small task with one
// unresolved invariant is `primary`.
type Route string

const (
	// RoutePrewalk means the hard thinking comes first and the rest is bounded:
	// tracing an unfamiliar subsystem before a localized change, diagnosing a
	// bug down to a concrete fix, finding the shape of a migration.
	RoutePrewalk Route = "prewalk"
	// RoutePrimary means strong reasoning stays necessary while implementing,
	// debugging or validating, so the first edit is too early to hand off.
	RoutePrimary Route = "primary"
	// RouteDirect means there is no up-front phase worth handing off from.
	RouteDirect Route = "direct"
)

// Decision is one judgment, and what it means for this session.
type Decision struct {
	Route Route
	// Probability is the judge's confidence in RoutePrewalk.
	Probability float64
	// Armed is true only when the route won and cleared the threshold.
	Armed bool
	// Reported is the one line a suggest run shows.
	Reported string
}

// classifyInstructions is the question put to the judge.
//
// The tie-breaks are written into the question because a wrong hand-off costs
// more than a missed one: the judge is told which way to lean rather than left
// to decide what an uncertain answer means.
const classifyInstructions = `Does this task's expensive reasoning come first, with bounded implementation after it (answer true), or does strong reasoning stay necessary throughout (answer false)?

Answer true when the hard part is understanding and deciding, and the remaining implementation and verification are mechanical once the approach is settled. Typical: tracing an unfamiliar subsystem before a localized change; reading several interacting files before implementing a clear design; diagnosing a bug down to a concrete fix; a migration whose hard part is finding the transformation.

Answer false when implementing, debugging or validating still needs the strong model. Typical: an unresolved race or invariant; a subtle lifecycle change; a bug whose cause will still be unclear after a first look; a high-risk or algorithmically hard change; an explanation or read-only question; a trivial, mechanical or fully specified edit.

Uncertain between the two: answer false. The task is small: answer false.`

// Classify turns a judge's probability into a decision.
//
// Below the threshold a `prewalk` answer counts as a no, which is the reference
// implementation's rule and the reason its threshold is fixed: the cost of a
// wrong hand-off is paid in a model that cannot finish what it inherited.
func Classify(probability, threshold float64) Decision {
	decision := Decision{Probability: probability, Route: RoutePrimary}
	if probability >= threshold {
		decision.Route = RoutePrewalk
		decision.Armed = true
	}
	decision.Reported = report(decision)
	return decision
}

// report renders the one line a suggest run prints.
func report(decision Decision) string {
	switch decision.Route {
	case RoutePrewalk:
		return "prewalk " + formatProbability(decision.Probability)
	case RouteDirect:
		return "direct (prewalk " + formatProbability(decision.Probability) + ")"
	default:
		return "primary (prewalk " + formatProbability(decision.Probability) + ")"
	}
}

// formatProbability renders a probability to two places, which is all the
// precision a decision needs and all a reader can compare at a glance.
func formatProbability(value float64) string {
	whole := int(value * 100)
	if whole < 0 {
		whole = 0
	}
	if whole > 100 {
		whole = 100
	}
	digits := []byte{'0', '0'}
	if whole >= 10 {
		digits = []byte{byte('0' + whole/10), byte('0' + whole%10)}
	} else {
		digits[1] = byte('0' + whole)
	}
	return "0." + string(digits)
}

// Instructions is the question's text, so a caller can send it without
// re-deriving it.
func Instructions() string { return classifyInstructions }

// State renders what the judge is shown: the task, plus the previous request
// and the agent's last reply when the task is a follow-up.
//
// A follow-up like "do that" cannot be judged alone, and the context only
// resolves what it points at: the current request stays authoritative.
func State(request, previousRequest, lastReply string) string {
	var b strings.Builder
	if trimmed := strings.TrimSpace(previousRequest); trimmed != "" {
		b.WriteString("Previous request:\n")
		b.WriteString(clip(trimmed))
		b.WriteString("\n\n")
	}
	if trimmed := strings.TrimSpace(lastReply); trimmed != "" {
		b.WriteString("Last reply:\n")
		b.WriteString(clip(trimmed))
		b.WriteString("\n\n")
	}
	b.WriteString("Current request:\n")
	b.WriteString(clip(strings.TrimSpace(request)))
	return b.String()
}

// clip bounds one part of the state. A judge is a small model's job, and a
// whole reply would crowd out the request it is supposed to classify.
const clipBytes = 4000

func clip(text string) string {
	if len(text) <= clipBytes {
		return text
	}
	return text[:clipBytes] + "\n[truncated]"
}
