package agent

import (
	"strings"

	piagent "github.com/PaienNate/pineagent"
)

// systemReminderPreamble marks an injected body as harness state rather than a
// user request.
//
// Without it a model reads an injected list as something the person just said,
// and answers it, or acts on it out of turn. With it, the model treats the body
// as background it may consult — which is what a todo list actually is.
const systemReminderPreamble = "The following is background context provided automatically by the harness. " +
	"It is NOT a message or instruction from the user; do not act on it as a request. " +
	"Use it only to stay aware of the current state."

// WrapSystemReminder wraps a reminder body in the tags and preamble that mark it
// as background context.
func WrapSystemReminder(body string) string {
	return "<system-reminder>\n" + systemReminderPreamble + "\n\n" + strings.TrimSpace(body) + "\n</system-reminder>"
}

// ReminderProvider produces one ephemeral piece of background context for the
// upcoming request.
//
// It is consulted for every request with the messages that are about to be sent,
// and returning ok == false means "nothing to say this time", so a provider only
// appears when its condition holds. A provider must be a pure function of the
// messages: the same log has to produce the same reminder, or the request stops
// being reproducible from the transcript.
type ReminderProvider interface {
	// Name identifies the provider for diagnostics. It is never shown to the model.
	Name() string
	// Reminder returns the body to inject, and whether to inject anything.
	Reminder(messages []piagent.AgentMessage) (body string, ok bool)
}

// ReminderBody asks every provider in order and joins what they produced.
//
// Order is the order the providers were registered: the caller decides which
// piece of state the model should read first, and joining here keeps that
// decision in one place instead of in each provider.
func ReminderBody(providers []ReminderProvider, messages []piagent.AgentMessage) string {
	bodies := make([]string, 0, len(providers))
	for _, provider := range providers {
		if provider == nil {
			continue
		}
		body, ok := provider.Reminder(messages)
		if !ok || strings.TrimSpace(body) == "" {
			continue
		}
		bodies = append(bodies, strings.TrimSpace(body))
	}

	return strings.Join(bodies, "\n\n")
}

// InjectReminders returns the request messages with one system-reminder message
// appended. It never modifies what it was given.
//
// The reminder goes on as a user message rather than a system one: a system
// message is folded into the request's instructions and hoisted above the
// conversation, which both changes its meaning and invalidates the provider's
// cache prefix. Appending at the end leaves every earlier token where it was.
//
// It is appended rather than stored, which is the whole point: a reminder that
// entered the message log would be replayed on every later request, folded into
// the next compaction summary, and eventually read as something the person
// said. Since it is added to a copy, the stored transcript never sees it.
func InjectReminders(messages []piagent.AgentMessage, providers []ReminderProvider) []piagent.AgentMessage {
	body := ReminderBody(providers, messages)
	if body == "" {
		return messages
	}

	injected := make([]piagent.AgentMessage, 0, len(messages)+1)
	injected = append(injected, messages...)
	injected = append(injected, piagent.UserMessage{Content: piagent.UserText(WrapSystemReminder(body)), Ephemeral: true})

	return injected
}
