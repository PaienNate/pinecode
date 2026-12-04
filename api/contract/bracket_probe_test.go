package contract_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/danielgtaylor/huma/v2"
	"github.com/danielgtaylor/huma/v2/adapters/humagin"
	"github.com/gin-gonic/gin"
)

// probes whether huma binds a query parameter whose name contains brackets, as
// the UI sends location[directory].
type bracketInput struct {
	LocationDirectory string `query:"location[directory]"`
}

type bracketOutput struct {
	Body struct {
		Got string `json:"got"`
	}
}

func TestBracketQueryParameter(t *testing.T) {
	app := gin.New()
	api := humagin.New(app, huma.DefaultConfig("t", "0"))
	huma.Register(api, huma.Operation{
		Method:      http.MethodGet,
		Path:        "/probe",
		OperationID: "probe.bracket",
	}, func(_ context.Context, in *bracketInput) (*bracketOutput, error) {
		out := &bracketOutput{}
		out.Body.Got = in.LocationDirectory
		return out, nil
	})

	resp := serveRequest(t, app, httptest.NewRequest(http.MethodGet, "/probe?location[directory]=%2Ftmp%2Fx", nil))
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("status = %d", resp.StatusCode)
	}

	var payload struct {
		Got string `json:"got"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&payload); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if payload.Got != "/tmp/x" {
		t.Fatalf("location[directory] bound to %q, want %q", payload.Got, "/tmp/x")
	}
}
