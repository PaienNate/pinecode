package contractimpl

import (
	"encoding/json"
	"errors"
	"net/http"
	"path/filepath"
	"testing"

	"github.com/ncruces/go-sqlite3/gormlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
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
		name   string
		err    error
		status int
		tag    string
		field  string
		value  any
	}{
		{"session", sessionNotFound("ses_1"), http.StatusNotFound, "SessionNotFoundError", "sessionID", "ses_1"},
		{"message", messageNotFound("ses_1", "msg_1"), http.StatusNotFound, "MessageNotFoundError", "messageID", "msg_1"},
		{"permission", permissionNotFound("per_1"), http.StatusNotFound, "PermissionNotFoundError", "requestID", "per_1"},
		{"form", formNotFound("frm_1"), http.StatusNotFound, "FormNotFoundError", "id", "frm_1"},
		{"form-settled", formAlreadySettled("frm_1"), http.StatusConflict, "FormAlreadySettledError", "id", "frm_1"},
	}

	for _, test := range cases {
		t.Run(test.name, func(t *testing.T) {
			var statused statusError
			ok := errors.As(test.err, &statused)
			if !ok {
				t.Fatalf("%T does not carry a status code", test.err)
			}
			if status := statused.GetStatus(); status != test.status {
				t.Errorf("status = %d, want %d", status, test.status)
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

// newTestDB opens a throwaway SQLite database. These handlers only ask whether one
// is configured before they look at the location, so no schema is needed.
func newTestDB(t *testing.T) *gorm.DB {
	t.Helper()
	handle, err := gorm.Open(gormlite.Open(filepath.Join(t.TempDir(), "contract.db")), &gorm.Config{
		Logger: logger.Default.LogMode(logger.Silent),
	})
	if err != nil {
		t.Fatalf("open database: %v", err)
	}
	t.Cleanup(func() {
		if pool, poolErr := handle.DB(); poolErr == nil {
			_ = pool.Close()
		}
	})
	return handle
}

// assertLocationMissing checks that a handler refused a server with no directory
// using the tag the client's catalog retry loop reads before it tries again.
func assertLocationMissing(t *testing.T, err error) {
	t.Helper()
	if err == nil {
		t.Fatal("err = nil, want a location-not-found answer")
	}
	encoded, marshalErr := json.Marshal(err)
	if marshalErr != nil {
		t.Fatalf("marshal: %v", marshalErr)
	}
	var body struct {
		Tag     string `json:"_tag"`
		Message string `json:"message"`
	}
	if unmarshalErr := json.Unmarshal(encoded, &body); unmarshalErr != nil {
		t.Fatalf("decode: %v (%s)", unmarshalErr, encoded)
	}
	if body.Tag != "LocationNotFoundError" {
		t.Fatalf("_tag = %q, want LocationNotFoundError (body: %s)", body.Tag, encoded)
	}
	if body.Message != "no location available" {
		t.Errorf("message = %q, want the no-location detail", body.Message)
	}
}

// A server started without a directory cannot serve a location. That used to be an
// untagged 404, which the client's catalog retry loop reads as a server fault and
// retries forever; it has to say the location is missing instead.
//
// New() fills an empty Directory from the process working directory, so the
// handlers are called on a bare Deps to reach the branch where there is none.
func TestMissingLocationDefaultAnswersTaggedNotFound(t *testing.T) {
	bare := Deps{Directory: "", DB: newTestDB(t)}

	t.Run("resolve", func(t *testing.T) {
		_, err := bare.resolve("")
		assertLocationMissing(t, err)
	})

	t.Run("locationGet", func(t *testing.T) {
		_, err := bare.locationGet(nil)
		assertLocationMissing(t, err)
	})

	// A directory the caller named is still served: the guard only fires when
	// there is nothing to name at all.
	t.Run("named directory is untouched", func(t *testing.T) {
		dir, err := bare.resolve(t.TempDir())
		if err != nil {
			t.Fatalf("resolve named directory: %v", err)
		}
		if dir == "" {
			t.Error("dir is empty")
		}
	})
}
