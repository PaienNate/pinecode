package contractimpl

import (
	"encoding/json"
	"testing"

	"auth/api/contract"
	"auth/model"
)

// modelRow is the stored row a projection reads: its id and when it was written.
func modelRow(id string, created int64) model.SessionEntryModel {
	return model.SessionEntryModel{ID: id, Created: created}
}

// A failed turn travels as the contract's Session.StructuredError, in the event
// and in the stored idle marker. The transcript reads the failure text off
// `error.message`, so a bare string there decodes to no message at all and the
// turn's Error row comes out empty — a provider failure looked like a turn that
// did nothing.
//
// These assert the marshalled payload, because the wire shape is the contract;
// holding a Go struct that happens to marshal to the wrong thing would not help.
func TestFailureEventCarriesTheStructuredError(t *testing.T) {
	encoded, err := json.Marshal(failureEvent("ses_1", "provider returned 503"))
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}

	var event struct {
		SessionID string         `json:"sessionID"`
		Error     map[string]any `json:"error"`
	}
	if err := json.Unmarshal(encoded, &event); err != nil {
		t.Fatalf("decode: %v (%s)", err, encoded)
	}
	if event.SessionID != "ses_1" {
		t.Errorf("sessionID = %q, want ses_1", event.SessionID)
	}
	if event.Error == nil {
		t.Fatalf("error is not an object: %s", encoded)
	}
	if event.Error["message"] != "provider returned 503" {
		t.Errorf("error.message = %v, want the provider text", event.Error["message"])
	}
	if event.Error["type"] == "" || event.Error["type"] == nil {
		t.Errorf("error.type = %v, want the contract's required type", event.Error["type"])
	}
}

func TestIdleMarkerDataCarriesTheFailureForTheTranscript(t *testing.T) {
	encoded, err := json.Marshal(idleMarkerData("failed", "provider returned 503"))
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}

	var marker struct {
		Outcome string         `json:"outcome"`
		Error   map[string]any `json:"error"`
	}
	if err := json.Unmarshal(encoded, &marker); err != nil {
		t.Fatalf("decode: %v (%s)", err, encoded)
	}
	if marker.Outcome != "failed" {
		t.Errorf("outcome = %q, want failed", marker.Outcome)
	}
	if marker.Error == nil {
		t.Fatalf("error is not an object: %s", encoded)
	}
	if marker.Error["message"] != "provider returned 503" {
		t.Errorf("error.message = %v, want the provider text", marker.Error["message"])
	}
}

func TestIdleMarkerDataLeavesASuccessfulTurnWithoutAnError(t *testing.T) {
	for _, outcome := range []string{"succeeded", "interrupted"} {
		if _, exists := idleMarkerData(outcome, "")["error"]; exists {
			t.Errorf("%s marker carries an error", outcome)
		}
	}
}

// The projection is the reload path: the marker goes through JSON on its way to
// the store and back, so this round-trips the real encoding instead of feeding a
// hand-built map that could drift from it.
func TestProjectIdleCarriesTheStoredFailure(t *testing.T) {
	encoded, err := json.Marshal(idleMarkerData("failed", "provider returned 503"))
	if err != nil {
		t.Fatalf("marshal marker: %v", err)
	}
	var stored map[string]any
	if err := json.Unmarshal(encoded, &stored); err != nil {
		t.Fatalf("decode marker: %v", err)
	}

	var out []contract.SessionMessageInfo
	projectIdle(stored, modelRow("msg_stored", 7), &out)

	if len(out) != 1 {
		t.Fatalf("projected %d messages, want 1", len(out))
	}
	idle, ok := out[0].Value.(contract.SessionMessageIdle)
	if !ok {
		t.Fatalf("projected %T, want contract.SessionMessageIdle", out[0].Value)
	}
	if idle.Outcome != "failed" {
		t.Errorf("outcome = %q, want failed", idle.Outcome)
	}
	if idle.Error == nil || idle.Error.Message != "provider returned 503" {
		t.Fatalf("error = %+v, want the stored failure text", idle.Error)
	}
}
