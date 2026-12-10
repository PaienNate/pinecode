package contractimpl

import (
	"context"
	"testing"
	"time"

	"auth/internal/llm"
)

func waitForPendingForm(t *testing.T, sessionID string) string {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		pending := forms.Pending(sessionID)
		if len(pending) > 0 {
			return pending[0].ID
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatalf("timed out waiting for pending form in session %s", sessionID)
	return ""
}

func TestAskACPElicitationSingleChoiceAndOther(t *testing.T) {
	schema := []byte(`{
		"type": "object",
		"properties": {
			"q1": {
				"type": "string",
				"title": "请选择方案：",
				"oneOf": [
					{"const": "1", "title": "方案 A"},
					{"const": "2", "title": "方案 B"}
				]
			},
			"q1_other": {
				"type": "string",
				"title": "Other",
				"description": "Optional free-form answer to: 请选择方案："
			}
		}
	}`)

	t.Run("selecting preset option returns const value", func(t *testing.T) {
		sid := "ses_elicit_single_1"
		done := make(chan llm.ElicitationAnswer, 1)
		go func() {
			ans, _ := askACPElicitation(context.Background(), sid, false, llm.ElicitationRequest{
				Mode:            "form",
				Message:         "The agent has a question.",
				RequestedSchema: schema,
			})
			done <- ans
		}()

		formID := waitForPendingForm(t, sid)
		pending := forms.Pending(sid)
		if len(pending) != 1 || pending[0].Metadata["kind"] != "question" {
			t.Fatalf("expected question dock form, got %+v", pending)
		}
		if len(pending[0].Fields) != 1 || !pending[0].Fields[0].Custom {
			t.Fatalf("expected q1_other folded into single custom field, got %+v", pending[0].Fields)
		}
		if err := forms.Reply(sid, formID, map[string][]string{"q1": {"1"}}); err != nil {
			t.Fatalf("Reply: %v", err)
		}
		ans := <-done
		if ans.Action != "accept" || ans.Content["q1"] != "1" {
			t.Fatalf("unexpected elicitation answer: %+v", ans)
		}
	})

	t.Run("typing custom answer routes to q1_other", func(t *testing.T) {
		sid := "ses_elicit_single_2"
		done := make(chan llm.ElicitationAnswer, 1)
		go func() {
			ans, _ := askACPElicitation(context.Background(), sid, false, llm.ElicitationRequest{
				Mode:            "form",
				Message:         "The agent has a question.",
				RequestedSchema: schema,
			})
			done <- ans
		}()

		formID := waitForPendingForm(t, sid)
		if err := forms.Reply(sid, formID, map[string][]string{"q1": {"方案 C"}}); err != nil {
			t.Fatalf("Reply: %v", err)
		}
		ans := <-done
		if ans.Action != "accept" || ans.Content["q1_other"] != "方案 C" {
			t.Fatalf("expected q1_other='方案 C', got %+v", ans)
		}
	})
}

func TestAskACPElicitationMultiSelectAndOther(t *testing.T) {
	schema := []byte(`{
		"type": "object",
		"properties": {
			"q1": {
				"type": "array",
				"title": "请选择你喜欢的水果：",
				"items": {
					"anyOf": [
						{"const": "1", "title": "苹果"},
						{"const": "2", "title": "香蕉"},
						{"const": "3", "title": "橘子"}
					]
				}
			},
			"q1_other": {
				"type": "string",
				"title": "Other"
			}
		}
	}`)
	sid := "ses_elicit_multi"
	done := make(chan llm.ElicitationAnswer, 1)
	go func() {
		ans, _ := askACPElicitation(context.Background(), sid, false, llm.ElicitationRequest{
			Mode:            "form",
			Message:         "The agent has a question.",
			RequestedSchema: schema,
		})
		done <- ans
	}()

	formID := waitForPendingForm(t, sid)
	if err := forms.Reply(sid, formID, map[string][]string{"q1": {"1", "2", "西瓜"}}); err != nil {
		t.Fatalf("Reply: %v", err)
	}
	ans := <-done
	if ans.Action != "accept" {
		t.Fatalf("action = %q, want accept", ans.Action)
	}
	picked, _ := ans.Content["q1"].([]string)
	if len(picked) != 2 || picked[0] != "1" || picked[1] != "2" {
		t.Fatalf("q1 = %#v, want [1 2]", ans.Content["q1"])
	}
	if ans.Content["q1_other"] != "西瓜" {
		t.Fatalf("q1_other = %#v, want 西瓜", ans.Content["q1_other"])
	}
}

func TestAskACPElicitationGenericSchemaForm(t *testing.T) {
	schema := []byte(`{
		"type": "object",
		"required": ["confirm", "retries"],
		"properties": {
			"confirm": {"type": "boolean", "title": "Continue?"},
			"retries": {"type": "integer", "title": "Max retries"}
		}
	}`)
	sid := "ses_elicit_generic"
	done := make(chan llm.ElicitationAnswer, 1)
	go func() {
		ans, _ := askACPElicitation(context.Background(), sid, false, llm.ElicitationRequest{
			Mode:            "form",
			Message:         "Provide run settings",
			RequestedSchema: schema,
		})
		done <- ans
	}()

	formID := waitForPendingForm(t, sid)
	pending := forms.Pending(sid)
	if len(pending) != 1 || pending[0].Metadata["kind"] != "mcp-elicitation" {
		t.Fatalf("expected mcp-elicitation dock form, got %+v", pending)
	}
	if err := forms.ReplyTyped(sid, formID, nil, map[string]any{"confirm": true, "retries": float64(3)}); err != nil {
		t.Fatalf("ReplyTyped: %v", err)
	}
	ans := <-done
	if ans.Action != "accept" || ans.Content["confirm"] != true || ans.Content["retries"] != int64(3) {
		t.Fatalf("unexpected generic elicitation answer: %+v", ans)
	}
}

func TestAskACPElicitationCustomSchemaVariants(t *testing.T) {
	t.Run("anyOf with free-form string branch enables custom", func(t *testing.T) {
		schema := []byte(`{
			"type": "object",
			"properties": {
				"framework": {
					"title": "Choose framework",
					"anyOf": [
						{"const": "solid", "title": "SolidJS"},
						{"const": "vue", "title": "Vue"},
						{"type": "string"}
					]
				}
			}
		}`)
		fields, specs, isQ := buildACPElicitationForm(llm.ElicitationRequest{
			Mode:            "form",
			RequestedSchema: schema,
		})
		if !isQ || len(fields) != 1 || !fields[0].Custom || len(fields[0].Options) != 2 {
			t.Fatalf("unexpected form fields: isQ=%v fields=%+v", isQ, fields)
		}
		if len(specs) != 1 || specs[0].otherKey != "" {
			t.Fatalf("unexpected specs: %+v", specs)
		}
	})

	t.Run("anyOf enum plus string branch enables custom", func(t *testing.T) {
		schema := []byte(`{
			"type": "object",
			"properties": {
				"env": {
					"title": "Target env",
					"anyOf": [
						{"enum": ["dev", "prod"]},
						{"type": "string"}
					]
				}
			}
		}`)
		fields, _, isQ := buildACPElicitationForm(llm.ElicitationRequest{
			Mode:            "form",
			RequestedSchema: schema,
		})
		if !isQ || len(fields) != 1 || !fields[0].Custom || len(fields[0].Options) != 2 {
			t.Fatalf("unexpected form fields: isQ=%v fields=%+v", isQ, fields)
		}
	})

	t.Run("standalone other and _custom companion fields are folded", func(t *testing.T) {
		singleSchema := []byte(`{
			"type": "object",
			"properties": {
				"choice": {
					"type": "string",
					"title": "Pick one",
					"enum": ["a", "b"]
				},
				"other": {
					"type": "string",
					"title": "Other"
				}
			}
		}`)
		fields, specs, isQ := buildACPElicitationForm(llm.ElicitationRequest{
			Mode:            "form",
			RequestedSchema: singleSchema,
		})
		if !isQ || len(fields) != 1 || !fields[0].Custom || specs[0].otherKey != "other" {
			t.Fatalf("expected standalone other folded, got isQ=%v fields=%+v specs=%+v", isQ, fields, specs)
		}

		customSchema := []byte(`{
			"type": "object",
			"properties": {
				"q1": {"type": "string", "title": "Q1", "enum": ["a", "b"]},
				"q1_custom": {"type": "string", "title": "Custom"}
			}
		}`)
		fields, specs, isQ = buildACPElicitationForm(llm.ElicitationRequest{
			Mode:            "form",
			RequestedSchema: customSchema,
		})
		if !isQ || len(fields) != 1 || !fields[0].Custom || specs[0].otherKey != "q1_custom" {
			t.Fatalf("expected q1_custom folded, got isQ=%v fields=%+v specs=%+v", isQ, fields, specs)
		}
	})
}

func TestACPProjectToolRawNamePriority(t *testing.T) {
	res := acpProjectToolEx(acpToolSource{
		RawName: "manage_task",
		Title:   "Background task status check",
		Kind:    "other",
		Input:   map[string]any{"Action": "status", "TaskId": "task-42"},
	})
	if res.Name != "acp_task" {
		t.Fatalf("Name = %q, want acp_task", res.Name)
	}
}
