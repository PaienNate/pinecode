// Package agent holds the context side of a turn: how large a conversation is,
// where it may be folded, and what a superseded tool result is rewritten to
// before a request goes out.
//
// Nothing here touches the session store or a provider. The caller owns both,
// which is what lets the same fold serve an automatic threshold, a manual
// /compact and an overflow recovery.
package agent

import (
	"auth/internal/core/piagent"
)

// EstimateText approximates the tokens a text costs.
//
// Four ASCII bytes to a token is the rule of thumb for code and English. A
// non-ASCII rune counts as one token on its own: UTF-8 spends three bytes on a
// Han character and no tokenizer gives it more than one.
func EstimateText(text string) int {
	if text == "" {
		return 0
	}

	ascii, wide := 0, 0
	for _, r := range text {
		if r < 128 {
			ascii++
			continue
		}
		wide++
	}

	return ascii/4 + wide
}

// EstimateContent is the cost of a block list: text, thinking and the tool
// arguments a call carries.
func EstimateContent(blocks piagent.ContentList) int {
	total := 0
	for _, block := range blocks {
		switch part := block.(type) {
		case piagent.TextContent:
			total += EstimateText(part.Text)
		case piagent.ThinkingContent:
			total += EstimateText(part.Thinking)
		case piagent.ToolCall:
			total += EstimateText(part.Name) + EstimateText(string(part.Arguments)) + 8
		case piagent.ImageContent:
			// A picture is billed by its tiles, which we cannot see from here; a
			// flat charge is closer than zero and keeps the estimate monotone.
			total += 1000
		case piagent.ResourceContent:
			// Attached workspace files are inlined into user prompts for non-ACP
			// providers, so they must count toward context size and cut budgets.
			total += EstimateText(part.Text) + EstimateText(part.URI) + 8
		}
	}

	return total
}

// EstimateMessage is one message's cost, framing included.
func EstimateMessage(message piagent.AgentMessage) int {
	switch typed := message.(type) {
	case piagent.SystemMessage:
		return EstimateText(typed.Content) + 4

	case piagent.UserMessage:
		return estimateUserContent(typed.Content) + 4

	case piagent.AssistantMessage:
		return EstimateContent(typed.Content) + 8

	case piagent.ToolResultMessage:
		return EstimateContent(typed.Content) + 8
	}

	return 8
}

// estimateUserContent is the cost of a user body, whichever shape it has.
func estimateUserContent(content piagent.UserContent) int {
	switch typed := content.(type) {
	case piagent.UserText:
		return EstimateText(string(typed))
	case piagent.UserBlocks:
		return EstimateContent(piagent.ContentList(typed))
	}

	return 0
}

// EstimateMessages sums a log.
func EstimateMessages(messages []piagent.AgentMessage) int {
	total := 0
	for _, message := range messages {
		total += EstimateMessage(message)
	}

	return total
}

// ContextTokens is how large the conversation is, in estimated tokens.
//
// The provider reports the size of the request it answered, which is exact but
// one request old. Everything the log holds after that message is estimated.
// With no reported usage yet the whole log is estimated.
func ContextTokens(messages []piagent.AgentMessage) int {
	for index := len(messages) - 1; index >= 0; index-- {
		assistant, ok := messages[index].(piagent.AssistantMessage)
		if !ok || assistant.Usage.Input <= 0 {
			continue
		}

		total := assistant.Usage.Input
		if assistant.Usage.Output > 0 {
			total += assistant.Usage.Output
		} else {
			total += EstimateMessage(assistant)
		}
		for _, message := range messages[index+1:] {
			total += EstimateMessage(message)
		}

		return total
	}

	return EstimateMessages(messages)
}
