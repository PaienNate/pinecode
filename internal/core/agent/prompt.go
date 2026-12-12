package agent

import (
	"fmt"
	"strconv"
	"strings"

	"auth/internal/core/prompts"
)

// Roles a session can hold. The empty role is an ordinary session, which renders
// the mode template and nothing else — the prompt it had before teams existed.
const (
	RoleOrdinary = ""
	RoleLeader   = prompts.RoleLeader
	RoleStaff    = prompts.RoleStaff
)

// StaffEntry is one member of the staff group as the leader reads it in its
// roster.
//
// NetTokens is what the member can actually hold once the system prompt, the
// tool schemas and the output reserve are taken out of its window. The leader
// splits work against that number, not against the headline window, so it is the
// only figure worth handing it.
type StaffEntry struct {
	// Model is the member's model reference, which is also how the leader names
	// it when it delegates.
	Model string
	// NetTokens is the member's usable context.
	NetTokens int
	Estimated bool
	// Price is the preformatted per-million input price, or a word such as
	// "本地" when the model runs on this machine and costs nothing per token.
	Price string
}

// Roster renders the staff block a leader reads.
//
// The output is stable for a given configuration on purpose: it lands in the
// system prompt, which is the provider's cache prefix, so a line that moves
// costs the whole conversation's cache. Prices and windows change when the
// configuration changes, which is rare and already cleared the cache anyway.
func Roster(entries []StaffEntry) string {
	if len(entries) == 0 {
		return ""
	}

	var b strings.Builder
	b.WriteString("Members (net = window minus system prompt, tool schemas and output reserve):\n")
	for _, entry := range entries {
		b.WriteString("- ")
		b.WriteString(entry.Model)
		b.WriteString(" · net ")
		b.WriteString(formatTokens(entry.NetTokens))
		if entry.Estimated {
			b.WriteString(" (estimated window)")
		}
		if price := strings.TrimSpace(entry.Price); price != "" {
			b.WriteString(" · ")
			b.WriteString(price)
		}
		b.WriteByte('\n')
	}

	return strings.TrimRight(b.String(), "\n")
}

// SystemPromptRequest is everything one turn needs to render its system prompt.
type SystemPromptRequest struct {
	// Role is RoleOrdinary, RoleLeader or RoleStaff.
	Role string

	// Base is the prompt the ordinary path already built for this turn. A leader
	// keeps it and gets its role block appended; staff drop it, because a member
	// reading the planner's instructions would spend its window on guidance that
	// does not apply to one task.
	Base string

	// Templates says where templates and role blocks are read from.
	Templates prompts.Templates

	// Data is the template data shared by the mode template and the role block.
	Data prompts.TemplateData

	// Staff is the roster a leader reads. Ignored for the other roles.
	Staff []StaffEntry
}

// SystemPrompt assembles the three layers this design has: the mode prompt, the
// role block, and the roster.
//
// An ordinary session gets Base back untouched — that branch is the guarantee
// that a workspace with no team behaves exactly as it did before teams existed.
func SystemPrompt(req SystemPromptRequest) (string, error) {
	role := strings.TrimSpace(req.Role)
	if role == RoleOrdinary {
		return req.Base, nil
	}

	source, err := prompts.RoleSource(role, req.Templates)
	if err != nil {
		return "", err
	}

	data := req.Data
	if role == RoleLeader {
		data.Subagents = Roster(req.Staff)
	} else {
		// A member is told about its own seat and nothing else: no roster, no
		// other members, no plan.
		data.Subagents = ""
	}
	// The role block is the child's own instructions, so the placeholder that
	// holds them would only repeat itself.
	data.SubagentRole = ""

	block, err := prompts.RenderSource(role, source, data)
	if err != nil {
		return "", err
	}

	switch role {
	case RoleLeader:
		// The roster is runtime data even when a custom template omits the placeholder.
		if data.Subagents != "" && !strings.Contains(block, data.Subagents) {
			block += "\n\n" + data.Subagents
		}
		if strings.TrimSpace(req.Base) == "" {
			return block, nil
		}
		return strings.TrimRight(req.Base, "\n") + "\n\n" + block, nil
	case RoleStaff:
		return block, nil
	default:
		return "", fmt.Errorf("unknown role %q", role)
	}
}

// formatTokens renders a token count the way a person reads it in a prompt:
// thousands collapse to k, and a fraction survives when rounding would hide a
// difference the leader cares about.
func formatTokens(n int) string {
	if n < 1000 {
		return strconv.Itoa(n)
	}

	thousands := n / 1000
	remainder := (n % 1000) / 100
	if remainder == 0 {
		return strconv.Itoa(thousands) + "k"
	}
	return fmt.Sprintf("%d.%dk", thousands, remainder)
}
