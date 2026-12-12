package subagent

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"auth/internal/workspace/tooling"
)

func TestEnvelopeKeepsTheFiveFields(t *testing.T) {
	got := Envelope(Result{
		Status:       "ok",
		Did:          "抽出了 cookie 读写函数",
		Files:        []string{"internal/webauth/cookie.go", " "},
		Checks:       []Check{{Cmd: "go build ./...", Exit: 0}},
		TranscriptID: "sess_7f3a",
	})

	for _, want := range []string{
		"status: ok",
		"did: 抽出了 cookie 读写函数",
		"files: internal/webauth/cookie.go",
		"checks: go build ./... (exit 0)",
		"transcript: sess_7f3a",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("the envelope is missing %q:\n%s", want, got)
		}
	}
	// 空文件表里那一项是空白，不该出现在报告里。
	if strings.Contains(got, ", ,") || strings.HasSuffix(got, "files: ") {
		t.Errorf("a blank file entry survived:\n%s", got)
	}
}

func TestEnvelopeOmitsWhatIsEmpty(t *testing.T) {
	got := Envelope(Result{Status: "blocked", Blocked: "给的片段与文件不匹配"})

	if strings.Contains(got, "did:") || strings.Contains(got, "files:") || strings.Contains(got, "checks:") {
		t.Errorf("an empty field was rendered:\n%s", got)
	}
	if !strings.Contains(got, "blocked: 给的片段与文件不匹配") {
		t.Errorf("the reason is missing:\n%s", got)
	}
}

func TestEnvelopeDefaultsAMissingStatusToBlocked(t *testing.T) {
	got := Envelope(Result{Did: "什么也没做"})
	if !strings.HasPrefix(got, "status: blocked") {
		t.Errorf("a report with no status did not read as blocked:\n%s", got)
	}
}

func TestEnvelopeFlattensMultiLineFields(t *testing.T) {
	got := Envelope(Result{Status: "failed", Blocked: "第一行\n第二行\n\n第三行"})
	if strings.Count(got, "\n") != 1 {
		t.Errorf("a multiline field broke the one-line-per-field shape:\n%s", got)
	}
	if !strings.Contains(got, "第一行 第二行 第三行") {
		t.Errorf("the field was not flattened:\n%s", got)
	}
}

// 信封的体积上限是领导上下文的闸门：worker 想说多少不重要，能进来多少才重要。
func TestEnvelopeIsBounded(t *testing.T) {
	long := strings.Repeat("这是一段很长的解释，用来证明成员话多也进不来。", 400)

	got := Envelope(Result{
		Status:       "ok",
		Did:          "改了三个文件",
		Blocked:      long,
		TranscriptID: "sess_deep",
	})

	if len(got) > maxEnvelopeBytes {
		t.Fatalf("the envelope is %d bytes, over the %d budget", len(got), maxEnvelopeBytes)
	}
	if !strings.Contains(got, "status: ok") || !strings.Contains(got, "did: 改了三个文件") {
		t.Errorf("the head of the report was cut away:\n%s", got)
	}
	if !strings.Contains(got, "[truncated]") {
		t.Errorf("a truncation left no marker:\n%s", got)
	}
	if !strings.Contains(got, "transcript: sess_deep") {
		t.Errorf("the transcript pointer was lost in the cut:\n%s", got)
	}
}

func TestToolSchemaNamesTheThreeArguments(t *testing.T) {
	tool := Tool(nil)

	if tool.Definition.Name != "subagent" {
		t.Fatalf("tool name = %q", tool.Definition.Name)
	}
	schema, ok := tool.Definition.InputSchema.(json.RawMessage)
	if !ok {
		t.Fatalf("schema is %T", tool.Definition.InputSchema)
	}
	for _, name := range []string{`"agent"`, `"description"`, `"prompt"`, `"required"`} {
		if !strings.Contains(string(schema), name) {
			t.Errorf("the schema is missing %s: %s", name, schema)
		}
	}
}

func TestToolRefusesAnIncompleteDelegation(t *testing.T) {
	var called bool
	tool := Tool(func(ctx context.Context, req Request) (Result, error) {
		called = true
		return Result{Status: "ok"}, nil
	})

	if _, err := tool.Execute(context.Background(), `{"description":"x"}`, nil); err == nil {
		t.Error("a delegation without a prompt was accepted")
	}
	if _, err := tool.Execute(context.Background(), `{"prompt":"y"}`, nil); err == nil {
		t.Error("a delegation without a description was accepted")
	}
	if called {
		t.Error("the runner ran for an invalid delegation")
	}
}

func TestToolReturnsTheEnvelope(t *testing.T) {
	tool := Tool(func(ctx context.Context, req Request) (Result, error) {
		if req.Description != "改 cookie" || req.Prompt != "把读写抽出来" {
			t.Errorf("the runner saw %+v", req)
		}
		return Result{Status: "ok", Did: "抽出来了", TranscriptID: "sess_1"}, nil
	})

	out, err := tool.Execute(context.Background(), `{"description":" 改 cookie ","prompt":"把读写抽出来"}`, nil)
	if err != nil {
		t.Fatalf("Execute: %v", err)
	}
	if !strings.Contains(out, "status: ok") || !strings.Contains(out, "transcript: sess_1") {
		t.Fatalf("unexpected envelope: %s", out)
	}
}

// 跑挂了也要给领导一份能读的报告：一个 Go error 会变成工具失败，
// 领导无法区分"活干砸了"和"参数写错了"。
func TestToolTurnsARunnerFailureIntoAFailedEnvelope(t *testing.T) {
	tool := Tool(func(ctx context.Context, req Request) (Result, error) {
		return Result{}, context.DeadlineExceeded
	})

	out, err := tool.Execute(context.Background(), `{"description":"x","prompt":"y"}`, nil)
	if err != nil {
		t.Fatalf("a runner failure escaped as a tool error: %v", err)
	}
	if !strings.Contains(out, "status: failed") || !strings.Contains(out, "context deadline exceeded") {
		t.Fatalf("unexpected envelope: %s", out)
	}
}

func TestToolWithoutARunnerFails(t *testing.T) {
	tool := Tool(nil)
	if _, err := tool.Execute(context.Background(), `{"description":"x","prompt":"y"}`, nil); err == nil {
		t.Fatal("a tool with no runner reported success")
	}
}

var _ = tooling.Env{}
