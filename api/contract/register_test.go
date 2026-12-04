package contract_test

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/danielgtaylor/huma/v2"
	"github.com/danielgtaylor/huma/v2/adapters/humagin"
	"github.com/gin-gonic/gin"

	"auth/api/contract"
)

// newAPI mounts every generated domain on a throwaway app.
func newAPI(t *testing.T) *gin.Engine {
	t.Helper()
	app := gin.New()
	api := humagin.New(app, huma.DefaultConfig("contract test", "0.0.1"))
	// A nil handler is the unimplemented state: every route must still answer.
	contract.RegisterAll(api, nil)
	return app
}

// TestEveryDomainIsMounted guards the ordering that makes the UI boot: a domain
// that is accidentally disabled answers 404, which no screen handles.
func TestEveryDomainIsMounted(t *testing.T) {
	for _, f := range contract.Features {
		if !f.Enabled {
			t.Errorf("domain %q is not mounted", f.Name)
		}
	}
	if len(contract.Features) == 0 {
		t.Fatal("no features generated")
	}
}

// TestUnimplementedOperationAnswersShapedBody proves the stub path: a feature
// with no handler returns its response type rather than an error, and collection
// fields are emptied so the UI can iterate them instead of receiving null.
func TestUnimplementedOperationAnswersShapedBody(t *testing.T) {
	app := newAPI(t)

	resp := serveRequest(t, app, httptest.NewRequest(http.MethodGet, "/api/session", nil))
	defer func() { _ = resp.Body.Close() }()

	if resp.StatusCode != http.StatusOK {
		body, _ := io.ReadAll(resp.Body)
		t.Fatalf("status = %d, want 200; body: %s", resp.StatusCode, body)
	}

	var payload map[string]json.RawMessage
	if err := json.NewDecoder(resp.Body).Decode(&payload); err != nil {
		t.Fatalf("decode body: %v", err)
	}

	raw, ok := payload["data"]
	if !ok {
		t.Fatalf("response has no data field: %v", payload)
	}
	var list []json.RawMessage
	if err := json.Unmarshal(raw, &list); err != nil {
		t.Fatalf("data is not an array but %s: %v", raw, err)
	}
	if list == nil {
		t.Fatal("data is null; Normalize must turn a nil slice into []")
	}
}

// TestOperationWithPathParameterAnswers covers huma's binding of a generated
// path parameter, which is the part most likely to reject a generated struct.
func TestOperationWithPathParameterAnswers(t *testing.T) {
	app := newAPI(t)

	resp := serveRequest(t, app, httptest.NewRequest(http.MethodGet, "/api/session/ses_1", nil))
	defer func() { _ = resp.Body.Close() }()

	if resp.StatusCode != http.StatusOK {
		body, _ := io.ReadAll(resp.Body)
		t.Fatalf("status = %d, want 200; body: %s", resp.StatusCode, body)
	}
}

// TestOpenAPIDocumentIncludesContractRoutes checks the generated operation paths
// reach huma's document, so a later heyapi run sees the whole surface.
func TestOpenAPIDocumentIncludesContractRoutes(t *testing.T) {
	app := gin.New()
	api := humagin.New(app, huma.DefaultConfig("contract test", "0.0.1"))
	contract.RegisterAll(api, nil)

	doc := api.OpenAPI()
	for _, path := range []string{"/api/session", "/api/session/{sessionID}", "/api/location"} {
		if _, ok := doc.Paths[path]; !ok {
			t.Errorf("openapi document is missing %s", path)
		}
	}
}

// serveRequest runs one request through the router and returns its response.
func serveRequest(t *testing.T, router *gin.Engine, req *http.Request) *http.Response {
	t.Helper()
	recorder := httptest.NewRecorder()
	router.ServeHTTP(recorder, req)
	return recorder.Result()
}
