package contractimpl

import (
	"encoding/json"
	"net/http"
	"testing"
)

// Every not-found this server answers has to carry the `_tag` the client's
// guards read, and the payload field those guards hand back to the caller. The
// bodies are built from the contract's *Encoded structs, so this pins the tag
// names and the fields rather than the Go types.
func TestNotFoundConstructorsWriteTheContractTags(t *testing.T) {
	type statusError interface {
		error
		GetStatus() int
	}

	cases := []struct {
		name  string
		err   error
		tag   string
		field string
		value any
	}{
		{"session", sessionNotFound("ses_1"), "SessionNotFoundError", "sessionID", "ses_1"},
		{"message", messageNotFound("ses_1", "msg_1"), "MessageNotFoundError", "messageID", "msg_1"},
		{"permission", permissionNotFound("per_1"), "PermissionNotFoundError", "requestID", "per_1"},
		{"form", formNotFound("frm_1"), "FormNotFoundError", "id", "frm_1"},
		{"form-settled", formAlreadySettled("frm_1"), "FormAlreadySettledError", "id", "frm_1"},
	}

	for _, test := range cases {
		t.Run(test.name, func(t *testing.T) {
			statused, ok := test.err.(statusError)
			if !ok {
				t.Fatalf("%T does not carry a status code", test.err)
			}
			if status := statused.GetStatus(); status != http.StatusNotFound {
				t.Errorf("status = %d, want 404", status)
			}
			encoded, err := json.Marshal(test.err)
			if err != nil {
				t.Fatalf("marshal: %v", err)
			}
			var body map[string]any
			if err := json.Unmarshal(encoded, &body); err != nil {
				t.Fatalf("decode: %v (%s)", err, encoded)
			}
			if body["_tag"] != test.tag {
				t.Errorf("_tag = %v, want %s (body: %s)", body["_tag"], test.tag, encoded)
			}
			if body[test.field] != test.value {
				t.Errorf("%s = %v, want %v (body: %s)", test.field, body[test.field], test.value, encoded)
			}
			if message, ok := body["message"].(string); !ok || message == "" {
				t.Errorf("message = %v, want text the UI can show", body["message"])
			}
		})
	}

	t.Run("location", func(t *testing.T) {
		encoded, err := json.Marshal(locationNotFound("/gone", "location is not a directory"))
		if err != nil {
			t.Fatalf("marshal: %v", err)
		}
		var body struct {
			Tag      string `json:"_tag"`
			Message  string `json:"message"`
			Location struct {
				Directory string `json:"directory"`
			} `json:"location"`
		}
		if err := json.Unmarshal(encoded, &body); err != nil {
			t.Fatalf("decode: %v (%s)", err, encoded)
		}
		if body.Tag != "LocationNotFoundError" {
			t.Errorf("_tag = %q, want LocationNotFoundError", body.Tag)
		}
		if body.Location.Directory != "/gone" {
			t.Errorf("location.directory = %q, want /gone", body.Location.Directory)
		}
		if body.Message == "" {
			t.Error("message is empty")
		}
	})
}
