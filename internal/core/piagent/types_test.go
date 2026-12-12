package piagent

import (
	"encoding/json"
	"testing"
)

// pi's log holds messages the model must never see. An unknown role has to
// survive a round trip, or importing a session from another application would
// silently drop entries.
func TestDecodeAgentMessageKeepsAnUnknownRole(t *testing.T) {
	raw := json.RawMessage(`{"role":"notification","text":"build finished","level":"info"}`)

	message, err := DecodeAgentMessage(raw)
	if err != nil {
		t.Fatalf("decode: %v", err)
	}

	custom, ok := message.(CustomMessage)
	if !ok {
		t.Fatalf("expected a CustomMessage, got %T", message)
	}
	if custom.Role() != "notification" {
		t.Fatalf("role = %q, want notification", custom.Role())
	}
	if string(custom.Raw) != string(raw) {
		t.Fatalf("payload = %s, want %s", custom.Raw, raw)
	}
}

// A message the model does see must decode into its own type, with content
// blocks recognised rather than left as raw JSON.
func TestDecodeAgentMessageReadsAssistantBlocks(t *testing.T) {
	raw := json.RawMessage(`{
		"role": "assistant",
		"content": [
			{"type": "text", "text": "listing"},
			{"type": "toolCall", "id": "c1", "name": "bash", "arguments": {"command": "ls"}}
		],
		"usage": {"input": 10, "output": 4, "cacheRead": 0, "cacheWrite": 0},
		"stopReason": "toolUse",
		"timestamp": 1700000000000
	}`)

	message, err := DecodeAgentMessage(raw)
	if err != nil {
		t.Fatalf("decode: %v", err)
	}

	assistant, ok := message.(AssistantMessage)
	if !ok {
		t.Fatalf("expected an AssistantMessage, got %T", message)
	}
	if assistant.StopReason != StopToolUse {
		t.Fatalf("stopReason = %q, want toolUse", assistant.StopReason)
	}
	if assistant.Usage.Input != 10 || assistant.Usage.Output != 4 {
		t.Fatalf("usage = %+v, want input 10 output 4", assistant.Usage)
	}
	if len(assistant.Content) != 2 {
		t.Fatalf("content blocks = %d, want 2", len(assistant.Content))
	}
	if text, ok := assistant.Content[0].(TextContent); !ok || text.Text != "listing" {
		t.Fatalf("block 0 = %#v, want text %q", assistant.Content[0], "listing")
	}

	call, ok := assistant.Content[1].(ToolCall)
	if !ok {
		t.Fatalf("block 1 = %T, want a ToolCall", assistant.Content[1])
	}
	if call.Name != "bash" || string(call.Arguments) != `{"command": "ls"}` {
		t.Fatalf("tool call = %+v, want bash with the model's arguments", call)
	}
}

// A user body is text or blocks, and both have to arrive as the user wrote
// them; pi stores the body unchanged and only converts at the model boundary.
func TestDecodeUserMessageAcceptsTextAndBlocks(t *testing.T) {
	text, err := DecodeAgentMessage(json.RawMessage(`{"role":"user","content":"hello","timestamp":1}`))
	if err != nil {
		t.Fatalf("decode text: %v", err)
	}
	user, ok := text.(UserMessage)
	if !ok {
		t.Fatalf("expected a UserMessage, got %T", text)
	}
	if plain, ok := user.Content.(UserText); !ok || string(plain) != "hello" {
		t.Fatalf("content = %#v, want plain text %q", user.Content, "hello")
	}

	blocks, err := DecodeAgentMessage(json.RawMessage(`{
		"role": "user",
		"content": [{"type": "text", "text": "see this"}, {"type": "image", "data": "aGk=", "mimeType": "image/png"}],
		"timestamp": 2
	}`))
	if err != nil {
		t.Fatalf("decode blocks: %v", err)
	}
	withBlocks, ok := blocks.(UserMessage)
	if !ok {
		t.Fatalf("expected a UserMessage, got %T", blocks)
	}
	list, ok := withBlocks.Content.(UserBlocks)
	if !ok {
		t.Fatalf("content = %T, want UserBlocks", withBlocks.Content)
	}
	if len(list) != 2 {
		t.Fatalf("blocks = %d, want 2", len(list))
	}
	if image, ok := list[1].(ImageContent); !ok || image.MIMEType != "image/png" {
		t.Fatalf("block 1 = %#v, want a png image", list[1])
	}
}

// A tool result carries whether the tool failed, which is what tells the model
// to adjust instead of treating an error as output.
func TestDecodeAgentMessageReadsToolResult(t *testing.T) {
	raw := json.RawMessage(`{
		"role": "toolResult",
		"toolCallId": "c1",
		"toolName": "bash",
		"content": [{"type": "text", "text": "permission denied"}],
		"isError": true,
		"timestamp": 3
	}`)

	message, err := DecodeAgentMessage(raw)
	if err != nil {
		t.Fatalf("decode: %v", err)
	}
	result, ok := message.(ToolResultMessage)
	if !ok {
		t.Fatalf("expected a ToolResultMessage, got %T", message)
	}
	if !result.IsError {
		t.Fatal("isError = false, want true")
	}
	if result.ToolCallID != "c1" || result.ToolName != "bash" {
		t.Fatalf("result = %+v, want the call it answers", result)
	}
}

// Content implementations carry no type field of their own, so the encoder has
// to add the discriminator the decoder dispatches on.
func TestMarshalContentAddsTheDiscriminator(t *testing.T) {
	encoded, err := MarshalContent(TextContent{Text: "hi"})
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	if string(encoded) != `{"text":"hi","type":"text"}` {
		t.Fatalf("encoded = %s, want the type discriminator", encoded)
	}

	decoded, err := DecodeContent(encoded)
	if err != nil {
		t.Fatalf("decode: %v", err)
	}
	if text, ok := decoded.(TextContent); !ok || text.Text != "hi" {
		t.Fatalf("decoded = %#v, want the same text", decoded)
	}
}

// A block type nobody ported yet must fail loudly: dropping it would hide a
// provider change instead of surfacing it.
func TestDecodeContentRejectsAnUnknownBlock(t *testing.T) {
	if _, err := DecodeContent(json.RawMessage(`{"type":"audio","data":"x"}`)); err == nil {
		t.Fatal("expected an error for an unsupported block type")
	}
}

// The type level is the contract: every message kind is a log entry, and only
// the four provider kinds may reach a request.
var (
	_ AgentMessage = CustomMessage{}
	_ AgentMessage = UserMessage{}
	_ AgentMessage = AssistantMessage{}
	_ AgentMessage = SystemMessage{}
	_ AgentMessage = ToolResultMessage{}

	_ Message = UserMessage{}
	_ Message = AssistantMessage{}
	_ Message = SystemMessage{}
	_ Message = ToolResultMessage{}
)
