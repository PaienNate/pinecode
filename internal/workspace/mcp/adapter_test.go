package mcp

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"

	piagent "github.com/PaienNate/pineagent"

	"auth/internal/workspace/tooling"
)

// aPNG is a valid one-pixel PNG, which is the smallest thing the read tool's
// normalizer accepts.
const aPNG = "iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAYAAAAfFcSJAAAADUlEQVR42mNkYPhfDwAChwGA60e6kgAAAABJRU5ErkJggg=="

// toolFor builds the adapter for one declared tool over a fake server.
func toolFor(t *testing.T, fake *fakeServer, env *tooling.Env) (*Tool, string) {
	t.Helper()

	pool, cwd := testPool(t, TrustAllow, time.Minute, map[string]*fakeServer{"srv": fake})
	pool.Flush(context.Background(), cwd)

	adapted := Tools(pool, cwd, env)
	if len(adapted) == 0 {
		t.Fatal("no tools were adapted")
	}
	return adapted[0].(*Tool), cwd
}

func TestToolNameIsComposedFromBothParts(t *testing.T) {
	// A native tool named apply_patch and a server tool named apply_patch must
	// never collide, which is what the prefix is for.
	if got := ToolName("goland", "apply_patch"); got != "goland_apply_patch" {
		t.Fatalf("name = %q", got)
	}

	// Characters a provider refuses are replaced rather than passed through.
	if got := ToolName("my server", "read:file"); got != "my_server_read_file" {
		t.Fatalf("name = %q", got)
	}

	// Two long names that share a prefix must stay distinct, and the result must
	// fit what a provider accepts.
	long := ToolName("a-very-long-server-name-that-goes-on", "and-a-very-long-tool-name-that-also-goes-on")
	other := ToolName("a-very-long-server-name-that-goes-on", "and-a-very-long-tool-name-that-also-goes-off")

	if len(long) > maxToolNameLength || len(other) > maxToolNameLength {
		t.Fatalf("names exceed %d: %q (%d) %q (%d)", maxToolNameLength, long, len(long), other, len(other))
	}
	if long == other {
		t.Fatalf("two tools truncated to the same name %q", long)
	}
}

func TestParametersFallBackToAnEmptyObject(t *testing.T) {
	tool := &Tool{info: ToolInfo{Server: "s", Name: "t"}}

	if got := string(tool.Parameters()); got != string(emptyObjectSchema) {
		t.Fatalf("parameters = %s, want the empty object schema", got)
	}

	tool.info.Schema = json.RawMessage(`{"type":"object","properties":{"a":{"type":"string"}}}`)
	if !strings.Contains(string(tool.Parameters()), `"a"`) {
		t.Fatal("a declared schema was replaced")
	}
}

func TestExecutionModeFollowsAnnotations(t *testing.T) {
	cases := map[string]struct {
		info ToolInfo
		want piagent.ToolExecutionMode
	}{
		"read only":   {ToolInfo{ReadOnly: true}, piagent.ToolExecutionParallel},
		"idempotent":  {ToolInfo{Idempotent: true}, piagent.ToolExecutionParallel},
		"plain write": {ToolInfo{}, piagent.ToolExecutionSequential},
	}

	for name, test := range cases {
		tool := &Tool{info: test.info}
		if got := tool.ExecutionMode(); got != test.want {
			t.Fatalf("%s: %q, want %q", name, got, test.want)
		}
	}
}

func TestExecuteReturnsText(t *testing.T) {
	tool, _ := toolFor(t, &fakeServer{tools: fakeTools()}, &tooling.Env{})

	result, err := tool.Execute(context.Background(), piagent.ToolCall{}, json.RawMessage(`{}`), nil)
	if err != nil {
		t.Fatalf("Execute returned a Go error, which would end the turn: %v", err)
	}
	if result.IsError {
		t.Fatalf("result = %+v", result)
	}

	text := textOf(result.Content)
	if text != "did read_file" {
		t.Fatalf("text = %q", text)
	}

	// The structured result is kept for the transcript and not for the model.
	if string(result.Details) != `{"tool":"read_file"}` {
		t.Fatalf("details = %s", result.Details)
	}
}

func TestExecuteReportsAServerErrorAsAResult(t *testing.T) {
	tool, _ := toolFor(t, &fakeServer{tools: fakeTools(), failTool: "read_file"}, &tooling.Env{})

	result, err := tool.Execute(context.Background(), piagent.ToolCall{}, json.RawMessage(`{}`), nil)
	if err != nil {
		t.Fatalf("Execute returned a Go error: %v", err)
	}
	if !result.IsError {
		t.Fatal("a server-side failure came back as success")
	}
	if text := textOf(result.Content); text != "it broke" {
		t.Fatalf("text = %q, want the server's own message", text)
	}
}

func TestExecuteSurvivesADeadServer(t *testing.T) {
	fake := &fakeServer{tools: fakeTools(), connectErr: errors.New("it will not start")}
	pool, cwd := testPool(t, TrustAllow, time.Minute, map[string]*fakeServer{"srv": fake})

	// The tools are listed from a previous catalog; the connection is gone. The
	// call is what discovers that, and it must come back as a result the model can
	// read rather than an error that ends the turn.
	pool.mu.Lock()
	pool.entries[key(cwd, "srv")] = &entry{
		dir:         cwd,
		declaration: Declaration{Name: "srv", Command: "x"},
		phase:       Idle{Retained: &Catalog{Tools: []ToolInfo{{Server: "srv", Name: "read_file"}}}},
	}
	pool.mu.Unlock()

	adapted := Tools(pool, cwd, &tooling.Env{})
	if len(adapted) != 1 {
		t.Fatalf("tools = %d, want 1", len(adapted))
	}

	result, err := adapted[0].Execute(context.Background(), piagent.ToolCall{}, json.RawMessage(`{}`), nil)
	if err != nil {
		t.Fatalf("Execute returned a Go error: %v", err)
	}
	if !result.IsError {
		t.Fatal("a dead server was reported as success")
	}
	if !strings.Contains(textOf(result.Content), "will not start") {
		t.Fatalf("text = %q, want the reason", textOf(result.Content))
	}
}

func TestExecuteInlinesAnImage(t *testing.T) {
	fake := &fakeServer{tools: fakeTools(), respond: func(string) *sdk.CallToolResult {
		data, err := base64.StdEncoding.DecodeString(aPNG)
		if err != nil {
			panic(err)
		}
		return &sdk.CallToolResult{Content: []sdk.Content{
			&sdk.TextContent{Text: "here is a picture"},
			&sdk.ImageContent{Data: data, MIMEType: "image/png"},
		}}
	}}
	tool, _ := toolFor(t, fake, &tooling.Env{})

	result, err := tool.Execute(context.Background(), piagent.ToolCall{}, json.RawMessage(`{}`), nil)
	if err != nil {
		t.Fatalf("Execute: %v", err)
	}

	var image *piagent.ImageContent
	for _, block := range result.Content {
		if typed, ok := block.(piagent.ImageContent); ok {
			image = &typed
		}
	}
	if image == nil {
		t.Fatalf("content = %+v, want an image block", result.Content)
	}
	if image.MIMEType != "image/png" || image.Data == "" {
		t.Fatalf("image = %+v", image)
	}
	if text := textOf(result.Content); text != "here is a picture" {
		t.Fatalf("text = %q", text)
	}
}

func TestExecuteRefusesAnImageTheModelCannotTake(t *testing.T) {
	fake := &fakeServer{tools: fakeTools(), respond: func(string) *sdk.CallToolResult {
		data, _ := base64.StdEncoding.DecodeString(aPNG)
		return &sdk.CallToolResult{Content: []sdk.Content{
			&sdk.ImageContent{Data: data, MIMEType: "image/png"},
		}}
	}}
	env := &tooling.Env{ImageRefusal: func() error { return errors.New("this model does not read images") }}

	tool, _ := toolFor(t, fake, env)

	result, err := tool.Execute(context.Background(), piagent.ToolCall{}, json.RawMessage(`{}`), nil)
	if err != nil {
		t.Fatalf("Execute: %v", err)
	}

	for _, block := range result.Content {
		if _, ok := block.(piagent.ImageContent); ok {
			t.Fatal("an image the model cannot read reached the transcript, where it would fail every later request")
		}
	}
	if text := textOf(result.Content); !strings.Contains(text, "does not read images") {
		t.Fatalf("text = %q, want the reason", text)
	}
}

func TestExecuteSavesABinaryAndNamesIt(t *testing.T) {
	fake := &fakeServer{tools: fakeTools(), respond: func(string) *sdk.CallToolResult {
		return &sdk.CallToolResult{Content: []sdk.Content{
			&sdk.TextContent{Text: strings.Repeat("x", 64)},
			&sdk.AudioContent{Data: []byte("binary payload"), MIMEType: "audio/mpeg"},
		}}
	}}
	sessionDir := t.TempDir()
	tool, _ := toolFor(t, fake, &tooling.Env{SessionDir: sessionDir})

	result, err := tool.Execute(context.Background(), piagent.ToolCall{}, json.RawMessage(`{}`), nil)
	if err != nil {
		t.Fatalf("Execute: %v", err)
	}

	text := textOf(result.Content)
	if !strings.Contains(text, "saved to") {
		t.Fatalf("text = %q, want the saved path named", text)
	}

	saved, err := filepath.Glob(filepath.Join(sessionDir, "mcp", "*.mp3"))
	if err != nil || len(saved) != 1 {
		t.Fatalf("saved = %v (%v), want one mp3 under the session's mcp directory", saved, err)
	}
	if content, err := os.ReadFile(saved[0]); err != nil || string(content) != "binary payload" {
		t.Fatalf("saved content = %q (%v)", content, err)
	}
}

func TestExecuteAppliesTheOutputLimit(t *testing.T) {
	fake := &fakeServer{tools: fakeTools(), respond: func(string) *sdk.CallToolResult {
		return &sdk.CallToolResult{Content: []sdk.Content{
			&sdk.TextContent{Text: strings.Repeat("line\n", 500)},
		}}
	}}
	// The limit lives in the turn's environment, and this adapter applies it
	// itself: it does not go through the tooling registry that does it for the
	// built-in tools.
	tool, _ := toolFor(t, fake, &tooling.Env{OutputLineLimits: map[string]int{"": 5}})

	result, err := tool.Execute(context.Background(), piagent.ToolCall{}, json.RawMessage(`{}`), nil)
	if err != nil {
		t.Fatalf("Execute: %v", err)
	}

	text := textOf(result.Content)
	if lines := strings.Count(text, "\n"); lines > 8 {
		t.Fatalf("text kept %d lines, want the 5-line limit applied", lines)
	}
	if !strings.Contains(text, "truncated") {
		t.Fatalf("text = %q, want the truncation marker", text)
	}
}

func TestCapStructuredDetailBoundsOversizedPayloads(t *testing.T) {
	small := json.RawMessage(`{"ok":true}`)
	if got := capStructuredDetail(small); string(got) != string(small) {
		t.Fatalf("small detail changed: %s", got)
	}

	huge := json.RawMessage(`{"blob":"` + strings.Repeat("a", maxStructuredDetailBytes+1000) + `"}`)
	got := capStructuredDetail(huge)
	if len(got) >= 256 || !strings.Contains(string(got), `"truncated":true`) {
		t.Fatalf("expected truncated summary for oversized structured detail, got %s", got)
	}
}

// textOf joins the text blocks of a result.
func textOf(content piagent.ContentList) string {
	texts := make([]string, 0, len(content))
	for _, block := range content {
		if typed, ok := block.(piagent.TextContent); ok {
			texts = append(texts, typed.Text)
		}
	}
	return strings.Join(texts, "\n")
}
