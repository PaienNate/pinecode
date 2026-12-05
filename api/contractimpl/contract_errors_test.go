package contractimpl_test

import (
	"encoding/json"
	"net/http"
	"testing"
)

// The UI tells one 404 from another by the `_tag` the body carries: a deleted
// session is dropped quietly, an unknown message is ignored. A generic problem
// document has no tag, so both arrived as unexpected errors and surfaced as a
// toast — the "sessionMessageGet failed" the reader saw on every model switch.
func TestNotFoundAnswersCarryTheTagTheUIReads(t *testing.T) {
	app, dir := newApp(t)

	status, body := post(t, app, "/api/session", map[string]any{
		"title":    "tagged not found",
		"location": map[string]any{"directory": dir},
	})
	if status != http.StatusOK {
		t.Fatalf("create status = %d, body: %s", status, body)
	}
	var created struct {
		Data struct {
			ID string `json:"id"`
		} `json:"data"`
	}
	if err := json.Unmarshal(body, &created); err != nil {
		t.Fatalf("decode created session: %v (%s)", err, body)
	}
	sessionID := created.Data.ID

	t.Run("an unknown message names itself", func(t *testing.T) {
		status, body := get(t, app, "/api/session/"+sessionID+"/message/msg_missing")
		if status != http.StatusNotFound {
			t.Fatalf("status = %d, want 404, body: %s", status, body)
		}
		var answer struct {
			Tag       string `json:"_tag"`
			Message   string `json:"message"`
			MessageID string `json:"messageID"`
			SessionID string `json:"sessionID"`
		}
		if err := json.Unmarshal(body, &answer); err != nil {
			t.Fatalf("decode: %v (%s)", err, body)
		}
		if answer.Tag != "MessageNotFoundError" {
			t.Errorf("_tag = %q, want MessageNotFoundError (body: %s)", answer.Tag, body)
		}
		if answer.MessageID != "msg_missing" {
			t.Errorf("messageID = %q, want msg_missing", answer.MessageID)
		}
		if answer.SessionID != sessionID {
			t.Errorf("sessionID = %q, want %q", answer.SessionID, sessionID)
		}
		if answer.Message == "" {
			t.Error("message is empty")
		}
	})

	t.Run("an unknown session names itself", func(t *testing.T) {
		status, body := get(t, app, "/api/session/ses_missing")
		if status != http.StatusNotFound {
			t.Fatalf("status = %d, want 404, body: %s", status, body)
		}
		var answer struct {
			Tag       string `json:"_tag"`
			Message   string `json:"message"`
			SessionID string `json:"sessionID"`
		}
		if err := json.Unmarshal(body, &answer); err != nil {
			t.Fatalf("decode: %v (%s)", err, body)
		}
		if answer.Tag != "SessionNotFoundError" {
			t.Errorf("_tag = %q, want SessionNotFoundError (body: %s)", answer.Tag, body)
		}
		if answer.SessionID != "ses_missing" {
			t.Errorf("sessionID = %q, want ses_missing", answer.SessionID)
		}
		if answer.Message == "" {
			t.Error("message is empty")
		}
	})
}
