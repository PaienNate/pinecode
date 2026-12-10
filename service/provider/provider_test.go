package provider

import (
	"context"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"

	"gorm.io/gorm"

	"auth/model"
	"auth/utils"
)

// testDB opens a throwaway SQLite database for one test. The row lifecycle lives
// in the database, so the package's first tests exercise it there rather than
// against a fake.
func testDB(t *testing.T) *gorm.DB {
	t.Helper()
	cfg := &utils.AppConfig{
		DSN:         filepath.Join(t.TempDir(), "provider.db"),
		DBLogLevel:  1, // silent
		AutoMigrate: true,
	}
	if err := model.DBInit(cfg); err != nil {
		t.Fatalf("DBInit: %v", err)
	}
	t.Cleanup(model.DBClose)
	return model.GetDB()
}

// unreachableBase is a base URL that fails instantly, so the best-effort model
// listing never slows a test down.
const unreachableBase = "http://127.0.0.1:1/v1"

// TestCreateStoresWireAPIAndHeaders is the row half of the Responses feature: the
// two settings a relay needs survive a write and a read.
func TestCreateStoresWireAPIAndHeaders(t *testing.T) {
	db := testDB(t)
	ctx := context.Background()

	row, err := Create(ctx, db, Input{
		Name:    "relay",
		Type:    "openai",
		APIKey:  "sk-test",
		BaseURL: unreachableBase,
		WireAPI: "responses",
		HTTPHeaders: map[string]string{
			"x-openai-actor-authorization": "local-image-extension",
		},
	})
	if err != nil {
		t.Fatalf("Create: %v", err)
	}

	got, err := Get(db, row.ID)
	if err != nil {
		t.Fatalf("Get: %v", err)
	}
	if got.WireAPI != "responses" {
		t.Errorf("wire_api = %q, want responses", got.WireAPI)
	}
	headers := HTTPHeaders(*got)
	if headers["x-openai-actor-authorization"] != "local-image-extension" {
		t.Errorf("headers = %v, want the configured header", headers)
	}
}

// TestCreateWithoutWireAPIDefaultsToChat proves an ordinary row stores nothing,
// so every provider created before the field existed reads as the chat path.
func TestCreateWithoutWireAPIDefaultsToChat(t *testing.T) {
	db := testDB(t)
	ctx := context.Background()

	row, err := Create(ctx, db, Input{Name: "plain", Type: "openai", APIKey: "sk-test", BaseURL: unreachableBase})
	if err != nil {
		t.Fatalf("Create: %v", err)
	}

	got, err := Get(db, row.ID)
	if err != nil {
		t.Fatalf("Get: %v", err)
	}
	if got.WireAPI != "" {
		t.Errorf("wire_api = %q, want empty", got.WireAPI)
	}
	if headers := HTTPHeaders(*got); len(headers) != 0 {
		t.Errorf("headers = %v, want none", headers)
	}
}

// TestUpdateKeepsWireAPIWhenUnset pins the "empty leaves it alone" rule the other
// string settings follow: editing a name must not silently reset the protocol.
func TestUpdateKeepsWireAPIWhenUnset(t *testing.T) {
	db := testDB(t)
	ctx := context.Background()

	row, err := Create(ctx, db, Input{
		Name:        "relay",
		Type:        "openai",
		APIKey:      "sk-test",
		BaseURL:     unreachableBase,
		WireAPI:     "responses",
		HTTPHeaders: map[string]string{"x-actor": "local"},
	})
	if err != nil {
		t.Fatalf("Create: %v", err)
	}

	updated, err := Update(db, row.ID, Input{DisplayName: "改名"})
	if err != nil {
		t.Fatalf("Update: %v", err)
	}
	if updated.WireAPI != "responses" {
		t.Errorf("wire_api = %q, want responses kept", updated.WireAPI)
	}
	if headers := HTTPHeaders(*updated); headers["x-actor"] != "local" {
		t.Errorf("headers = %v, want the stored header kept", headers)
	}
}

// TestCreateRejectsUnknownWireAPI is the guard against a typo silently falling
// back to a protocol the user did not choose.
func TestCreateRejectsUnknownWireAPI(t *testing.T) {
	db := testDB(t)
	ctx := context.Background()

	_, err := Create(ctx, db, Input{Name: "typo", Type: "openai", BaseURL: unreachableBase, WireAPI: "respones"})
	if err == nil {
		t.Fatal("Create accepted an unknown wire_api, want an error")
	}
}

// TestCreateRejectsWireAPIOnAnotherType keeps the field from looking like it
// works where nothing reads it.
func TestCreateRejectsWireAPIOnAnotherType(t *testing.T) {
	db := testDB(t)
	ctx := context.Background()

	_, err := Create(ctx, db, Input{Name: "claude", Type: "anthropic", APIKey: "sk-test", WireAPI: "responses"})
	if err == nil {
		t.Fatal("Create accepted wire_api on an anthropic row, want an error")
	}
}

// TestUpdateClearsHeadersWhenGivenAnEmptyObject is the exit a wrong header needs:
// an absent member keeps the stored headers, an empty object removes them.
func TestUpdateClearsHeadersWhenGivenAnEmptyObject(t *testing.T) {
	db := testDB(t)
	ctx := context.Background()

	row, err := Create(ctx, db, Input{
		Name: "relay", Type: "openai", BaseURL: unreachableBase,
		WireAPI:     "responses",
		HTTPHeaders: map[string]string{"x-actor": "local"},
	})
	if err != nil {
		t.Fatalf("Create: %v", err)
	}

	cleared, err := Update(db, row.ID, Input{HTTPHeaders: map[string]string{}})
	if err != nil {
		t.Fatalf("Update: %v", err)
	}
	if headers := HTTPHeaders(*cleared); len(headers) != 0 {
		t.Errorf("headers = %v, want them cleared", headers)
	}
}

// TestUpdateTypeChangeDropsWireSettings pins the server-side decision: moving a
// row onto a type that has no wire protocol drops the protocol and its headers
// instead of rejecting the save or carrying a setting nothing reads.
func TestUpdateTypeChangeDropsWireSettings(t *testing.T) {
	db := testDB(t)
	ctx := context.Background()

	row, err := Create(ctx, db, Input{
		Name: "relay", Type: "openai", APIKey: "sk-test", BaseURL: unreachableBase,
		WireAPI:     "responses",
		HTTPHeaders: map[string]string{"x-actor": "local"},
	})
	if err != nil {
		t.Fatalf("Create: %v", err)
	}

	// The client round-trips the row's own wireAPI, which is what the editor
	// sends back after reading it from provider.list.
	moved, err := Update(db, row.ID, Input{Type: "anthropic", APIKey: "sk-test", WireAPI: "responses"})
	if err != nil {
		t.Fatalf("Update: %v", err)
	}
	if moved.WireAPI != "" {
		t.Errorf("wire_api = %q, want it dropped with the type", moved.WireAPI)
	}
	if headers := HTTPHeaders(*moved); len(headers) != 0 {
		t.Errorf("headers = %v, want them dropped with the type", headers)
	}
}

// TestListModelsSendsRowHeaders is what keeps the model picker usable on the
// relay this feature exists for: its /models endpoint wants the same header the
// completions endpoint does, so the listing has to carry it too.
func TestListModelsSendsRowHeaders(t *testing.T) {
	var gotHeader string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotHeader = r.Header.Get("X-Openai-Actor-Authorization")
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"data":[{"id":"gpt-5.5"}]}`))
	}))
	t.Cleanup(srv.Close)

	row := &model.ProviderModel{
		Name:        "relay",
		Type:        "openai",
		BaseURL:     srv.URL,
		WireAPI:     "responses",
		HTTPHeaders: `{"x-openai-actor-authorization":"local-image-extension"}`,
	}
	models, err := listModels(context.Background(), row)
	if err != nil {
		t.Fatalf("listModels: %v", err)
	}
	if gotHeader != "local-image-extension" {
		t.Errorf("listing header = %q, want the row's header", gotHeader)
	}
	if len(models) != 1 || models[0].ID != "gpt-5.5" {
		t.Errorf("models = %v, want the served one", models)
	}
}

func TestCreateAutoGeneratesUniqueSlugWhenNameOmitted(t *testing.T) {
	db := testDB(t)
	ctx := context.Background()

	first, err := Create(ctx, db, Input{DisplayName: "我的 OpenAI", Type: "openai", BaseURL: unreachableBase})
	if err != nil {
		t.Fatalf("Create first: %v", err)
	}
	if first.Name != "openai" {
		t.Fatalf("first.Name = %q, want openai", first.Name)
	}
	if first.DisplayName != "我的 OpenAI" {
		t.Fatalf("first.DisplayName = %q, want 我的 OpenAI", first.DisplayName)
	}

	second, err := Create(ctx, db, Input{DisplayName: "备用中转站", Type: "openai", BaseURL: unreachableBase})
	if err != nil {
		t.Fatalf("Create second: %v", err)
	}
	if second.Name != "openai-2" {
		t.Fatalf("second.Name = %q, want openai-2", second.Name)
	}
}
