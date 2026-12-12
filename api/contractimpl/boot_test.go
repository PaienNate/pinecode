package contractimpl_test

import (
	"bytes"
	"crypto/sha1"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/danielgtaylor/huma/v2"
	"github.com/danielgtaylor/huma/v2/adapters/humagin"
	"github.com/gin-gonic/gin"
	"github.com/ncruces/go-sqlite3/gormlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"

	"auth/api/contract"
	"auth/api/contractimpl"
	"auth/internal/workspace/snapshot"
	"auth/model"
	"auth/service/session"
)

// newDB opens a throwaway SQLite database with the two tables the implemented
// operations touch. The server uses model.GetDB(); tests inject their own so
// they never share state.
func newDB(t *testing.T) *gorm.DB {
	t.Helper()
	path := filepath.Join(t.TempDir(), "contract.db")
	handle, err := gorm.Open(gormlite.Open(path), &gorm.Config{
		Logger: logger.Default.LogMode(logger.Silent),
	})
	if err != nil {
		t.Fatalf("open database: %v", err)
	}
	t.Cleanup(func() {
		if pool, err := handle.DB(); err == nil {
			_ = pool.Close()
		}
	})
	if err := handle.AutoMigrate(&model.ManagedWorktree{}, &model.ProjectModel{}, &model.SessionModel{}, &model.PromptOverrideModel{}, &model.SessionEntryModel{}, &model.ProviderModel{}); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	return handle
}

// newApp mounts the whole contract with the boot implementations wired in.
func newApp(t *testing.T) (*gin.Engine, string) {
	t.Helper()
	app, dir, _ := newAppWithDB(t)
	return app, dir
}

// newAppWithDB is newApp plus the database, for tests that write rows directly.
func newAppWithDB(t *testing.T) (*gin.Engine, string, *gorm.DB) {
	t.Helper()

	dir := t.TempDir()
	if resolved, err := filepath.EvalSymlinks(dir); err == nil {
		dir = resolved
	}

	database := newDB(t)
	snapStore, err := snapshot.NewStore(t.TempDir())
	if err != nil {
		t.Fatalf("create test snapshot store: %v", err)
	}
	t.Cleanup(snapStore.Close)
	deps := contractimpl.PrepareDeps(contractimpl.Deps{
		Directory: dir,
		Version:   "9.9.9-test",
		StartedAt: time.UnixMilli(1_700_000_000_000),
		DB:        database,
		Snapshots: snapStore,
	})
	t.Cleanup(func() {
		if deps.Jobs != nil {
			deps.Jobs.Shutdown()
		}
		if deps.Terminals != nil {
			deps.Terminals.Shutdown()
		}
	})
	app := gin.New()
	api := humagin.New(app, huma.DefaultConfig("boot test", "0.0.1"))
	contract.RegisterAll(api, contractimpl.New(deps))
	return app, dir, database
}

func get(t *testing.T, app *gin.Engine, path string) (int, []byte) {
	t.Helper()
	recorder := httptest.NewRecorder()
	app.ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, path, nil))
	return recorder.Code, recorder.Body.Bytes()
}

func post(t *testing.T, app *gin.Engine, path string, payload any) (int, []byte) {
	t.Helper()
	encoded, err := json.Marshal(payload)
	if err != nil {
		t.Fatalf("encode payload: %v", err)
	}
	// bytes.NewReader lets httptest compute Content-Length; an opaque io.Reader
	// would send -1 and fiber rejects that.
	req := httptest.NewRequest(http.MethodPost, path, bytes.NewReader(encoded))
	req.Header.Set("Content-Type", "application/json")

	recorder := httptest.NewRecorder()
	app.ServeHTTP(recorder, req)
	return recorder.Code, recorder.Body.Bytes()
}

func projectID(canonical string) string {
	sum := sha1.Sum([]byte("directory:" + canonical))
	return hex.EncodeToString(sum[:])
}

func TestEveryDomainIsMounted(t *testing.T) {
	for _, f := range contract.Features {
		if !f.Enabled {
			t.Errorf("domain %q is not mounted", f.Name)
		}
	}
}

func TestServerInfo(t *testing.T) {
	app, _ := newApp(t)
	status, body := get(t, app, "/api/info")
	if status != http.StatusOK {
		t.Fatalf("status = %d, body: %s", status, body)
	}

	var payload struct {
		Version string `json:"version"`
		Pid     int64  `json:"pid"`
	}
	if err := json.Unmarshal(body, &payload); err != nil {
		t.Fatalf("decode: %v (%s)", err, body)
	}
	if payload.Version != "9.9.9-test" {
		t.Errorf("version = %q, want the configured one", payload.Version)
	}
	if payload.Pid != int64(os.Getpid()) {
		t.Errorf("pid = %d, want %d", payload.Pid, os.Getpid())
	}
}

// TestLocationGetRegistersTheProject is the "open a folder" path: resolving a
// location is what makes the project appear in the sidebar, because the
// contract has no project create endpoint.
func TestLocationGetRegistersTheProject(t *testing.T) {
	app, dir := newApp(t)

	status, body := get(t, app, "/api/location")
	if status != http.StatusOK {
		t.Fatalf("status = %d, body: %s", status, body)
	}

	var loc struct {
		Directory string `json:"directory"`
		Project   struct {
			ID        string `json:"id"`
			Canonical string `json:"canonical"`
			Directory string `json:"directory"`
		} `json:"project"`
	}
	if err := json.Unmarshal(body, &loc); err != nil {
		t.Fatalf("decode: %v (%s)", err, body)
	}
	if loc.Directory != dir {
		t.Errorf("directory = %q, want %q", loc.Directory, dir)
	}
	if want := projectID(dir); loc.Project.ID != want {
		t.Errorf("project.id = %q, want the path-derived %q", loc.Project.ID, want)
	}

	// The project is now listed.
	status, body = get(t, app, "/api/project")
	if status != http.StatusOK {
		t.Fatalf("project.list status = %d, body: %s", status, body)
	}
	var projects []struct {
		ID        string `json:"id"`
		Canonical string `json:"canonical"`
	}
	if err := json.Unmarshal(body, &projects); err != nil {
		t.Fatalf("decode: %v (%s)", err, body)
	}
	if len(projects) != 1 {
		t.Fatalf("got %d projects, want 1: %s", len(projects), body)
	}
	if projects[0].Canonical != dir {
		t.Errorf("canonical = %q, want %q", projects[0].Canonical, dir)
	}
}

// TestProjectListStartsEmpty pins the fresh-database behaviour: nothing is
// invented until a location has actually been resolved.
func TestProjectListStartsEmpty(t *testing.T) {
	app, _ := newApp(t)
	status, body := get(t, app, "/api/project")
	if status != http.StatusOK {
		t.Fatalf("status = %d, body: %s", status, body)
	}
	var projects []json.RawMessage
	if err := json.Unmarshal(body, &projects); err != nil {
		t.Fatalf("decode: %v (%s)", err, body)
	}
	if projects == nil {
		t.Fatal("projects is null, the UI iterates it")
	}
	if len(projects) != 0 {
		t.Fatalf("got %d projects on a fresh database, want 0", len(projects))
	}
}

// TestOpeningASecondFolderListsTwoProjects covers adding folders: each resolved
// directory becomes its own project, newest first.
func TestOpeningASecondFolderListsTwoProjects(t *testing.T) {
	app, dir := newApp(t)

	other := t.TempDir()
	if resolved, err := filepath.EvalSymlinks(other); err == nil {
		other = resolved
	}

	if status, body := get(t, app, "/api/location?location%5Bdirectory%5D="+other); status != http.StatusOK {
		t.Fatalf("second location status = %d, body: %s", status, body)
	}
	if status, body := get(t, app, "/api/location"); status != http.StatusOK {
		t.Fatalf("first location status = %d, body: %s", status, body)
	}

	status, body := get(t, app, "/api/project")
	if status != http.StatusOK {
		t.Fatalf("status = %d, body: %s", status, body)
	}
	var projects []struct {
		Canonical string `json:"canonical"`
	}
	if err := json.Unmarshal(body, &projects); err != nil {
		t.Fatalf("decode: %v (%s)", err, body)
	}
	if len(projects) != 2 {
		t.Fatalf("got %d projects, want 2: %s", len(projects), body)
	}
	// The most recently opened project comes first.
	if projects[0].Canonical != dir {
		t.Errorf("first project = %q, want the most recently opened %q", projects[0].Canonical, dir)
	}
}

func TestLocationRejectsMissingDirectory(t *testing.T) {
	app, _ := newApp(t)
	status, _ := get(t, app, "/api/location?location%5Bdirectory%5D=/definitely/not/here")
	if status != http.StatusNotFound {
		t.Fatalf("status = %d, want 404", status)
	}
}

// TestSessionCreateAndList is the new-conversation path: creating a session
// under a folder makes it show up in that project's list.
func TestSessionCreateAndList(t *testing.T) {
	app, dir := newApp(t)

	status, body := post(t, app, "/api/session", map[string]any{
		"title":    "first conversation",
		"location": map[string]any{"directory": dir},
	})
	if status != http.StatusOK {
		t.Fatalf("create status = %d, body: %s", status, body)
	}

	var created struct {
		Data struct {
			ID        string `json:"id"`
			ProjectID string `json:"projectID"`
			Title     string `json:"title"`
			Location  struct {
				Directory string `json:"directory"`
			} `json:"location"`
		} `json:"data"`
	}
	if err := json.Unmarshal(body, &created); err != nil {
		t.Fatalf("decode: %v (%s)", err, body)
	}
	if created.Data.ID == "" || created.Data.ID[:4] != "ses_" {
		t.Errorf("id = %q, want a ses_ identifier", created.Data.ID)
	}
	if want := projectID(dir); created.Data.ProjectID != want {
		t.Errorf("projectID = %q, want %q", created.Data.ProjectID, want)
	}
	if created.Data.Title != "first conversation" {
		t.Errorf("title = %q", created.Data.Title)
	}

	// Listed under its project.
	status, body = get(t, app, "/api/session?project="+created.Data.ProjectID)
	if status != http.StatusOK {
		t.Fatalf("list status = %d, body: %s", status, body)
	}
	var listed struct {
		Data []struct {
			ID string `json:"id"`
		} `json:"data"`
	}
	if err := json.Unmarshal(body, &listed); err != nil {
		t.Fatalf("decode: %v (%s)", err, body)
	}
	if len(listed.Data) != 1 || listed.Data[0].ID != created.Data.ID {
		t.Fatalf("listed %d sessions, want the created one: %s", len(listed.Data), body)
	}

	// And fetched by id.
	status, body = get(t, app, "/api/session/"+created.Data.ID)
	if status != http.StatusOK {
		t.Fatalf("get status = %d, body: %s", status, body)
	}
}

func TestSessionListIsScopedToItsProject(t *testing.T) {
	app, dir := newApp(t)

	other := t.TempDir()
	if resolved, err := filepath.EvalSymlinks(other); err == nil {
		other = resolved
	}

	for _, directory := range []string{dir, other} {
		if status, body := post(t, app, "/api/session", map[string]any{
			"title":    directory,
			"location": map[string]any{"directory": directory},
		}); status != http.StatusOK {
			t.Fatalf("create in %s: status = %d, body: %s", directory, status, body)
		}
	}

	status, body := get(t, app, "/api/session?project="+projectID(dir))
	if status != http.StatusOK {
		t.Fatalf("status = %d, body: %s", status, body)
	}
	var listed struct {
		Data []struct {
			Title string `json:"title"`
		} `json:"data"`
	}
	if err := json.Unmarshal(body, &listed); err != nil {
		t.Fatalf("decode: %v (%s)", err, body)
	}
	if len(listed.Data) != 1 {
		t.Fatalf("got %d sessions for the project, want 1: %s", len(listed.Data), body)
	}
	if listed.Data[0].Title != dir {
		t.Errorf("title = %q, want the session of %q", listed.Data[0].Title, dir)
	}
}

func TestSessionGetUnknownSessionIs404(t *testing.T) {
	app, _ := newApp(t)
	status, _ := get(t, app, "/api/session/ses_missing")
	if status != http.StatusNotFound {
		t.Fatalf("status = %d, want 404", status)
	}
}

func TestListOperationsAnswerEmptyCollections(t *testing.T) {
	app, dir := newApp(t)

	for _, path := range []string{"/api/model", "/api/provider", "/api/agent"} {
		status, body := get(t, app, path)
		if status != http.StatusOK {
			t.Fatalf("%s: status = %d, body: %s", path, status, body)
		}
		var payload struct {
			Data     []json.RawMessage `json:"data"`
			Location struct {
				Directory string `json:"directory"`
			} `json:"location"`
		}
		if err := json.Unmarshal(body, &payload); err != nil {
			t.Fatalf("%s: decode: %v (%s)", path, err, body)
		}
		if payload.Data == nil {
			t.Errorf("%s: data is null, want []", path)
		}
		if payload.Location.Directory != dir {
			t.Errorf("%s: location.directory = %q, want %q", path, payload.Location.Directory, dir)
		}
	}
}

func TestConfigGetAnswersEmptyDocument(t *testing.T) {
	app, _ := newApp(t)
	status, body := get(t, app, "/api/config")
	if status != http.StatusOK {
		t.Fatalf("status = %d, body: %s", status, body)
	}
	var entries []json.RawMessage
	if err := json.Unmarshal(body, &entries); err != nil {
		t.Fatalf("decode: %v (%s)", err, body)
	}
	if entries == nil {
		t.Error("config is null, want []")
	}
}

func TestStreamResponsesDistinguishContentMissingAndUnsupported(t *testing.T) {
	app, dir := newApp(t)
	t.Setenv("PINECODE_FILE_ROOT", dir)
	data := []byte{0x00, 0xff, 0x0a}
	if err := os.WriteFile(filepath.Join(dir, "sample.bin"), data, 0600); err != nil {
		t.Fatal(err)
	}
	status, body := get(t, app, "/api/fs/read/sample.bin")
	if status != http.StatusOK || !bytes.Equal(body, data) {
		t.Fatalf("existing file: status = %d, body = %x; want 200, %x", status, body, data)
	}
	status, body = get(t, app, "/api/fs/read/some/file")
	var missing contract.FileNotFoundErrorEncoded
	if err := json.Unmarshal(body, &missing); err != nil || status != http.StatusNotFound || missing.Tag != "FileNotFoundError" || missing.Path != "some/file" {
		t.Fatalf("missing file: status = %d, body = %s", status, body)
	}
	status, body = get(t, app, "/api/experimental/skill/s1/file/a/b")
	if status != http.StatusNotFound {
		t.Fatalf("missing skill file: status = %d, want 404; body = %s", status, body)
	}
	status, body = get(t, app, "/api/experimental/media/deadbeef")
	if status != http.StatusNotFound {
		t.Fatalf("missing media blob: status = %d, want 404; body = %s", status, body)
	}
}

// TestDeclaredButUnbackedReadsAnswerEmptyNot501 covers the operations the UI
// polls on every session open but no store backs yet: an empty, correctly shaped
// 200 keeps the panels empty without a failed request in the browser console.
func TestDeclaredButUnbackedReadsAnswerEmptyNot501(t *testing.T) {
	app, dir := newApp(t)
	query := "?location%5Bdirectory%5D=" + url.QueryEscape(dir)

	cases := []struct {
		name string
		path string
		want string
	}{
		{"job", "/api/experimental/job?sessionID=ses_x&descendants=true&status=running", `"data":[]`},
		{"flag", "/api/experimental/flag" + query, `"todo":true`},
	}
	for _, tc := range cases {
		status, body := get(t, app, tc.path)
		if status != http.StatusOK {
			t.Fatalf("%s: status = %d, want 200; body = %s", tc.name, status, body)
		}
		if !bytes.Contains(body, []byte(tc.want)) {
			t.Fatalf("%s: body = %s, want it to contain %s", tc.name, body, tc.want)
		}
	}
	if status, _ := get(t, app, "/api/reference"+query); status != http.StatusNotFound {
		t.Fatalf("retired /api/reference: status = %d, want 404", status)
	}
}

// TestSessionMessageListProjectsTheLog covers the pi-format import: entries are
// stored as their own records, and a tool result is merged into the assistant
// message that called the tool, which is how the UI renders one tool card.
func TestSessionMessageListProjectsTheLog(t *testing.T) {
	app, dir, database := newAppWithDB(t)

	status, body := post(t, app, "/api/session", map[string]any{
		"title":    "带工具调用",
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
		t.Fatalf("decode session: %v", err)
	}

	if err := session.Append(database, created.Data.ID,
		session.Entry{Type: "message", Data: map[string]any{"role": "user", "content": "你好"}},
		session.Entry{Type: "message", Data: map[string]any{
			"role":  "assistant",
			"model": map[string]any{"id": "m1", "providerID": "p1"},
			"content": []any{
				map[string]any{"type": "text", "text": "我来看看"},
				map[string]any{"type": "thinking", "thinking": "先列目录"},
				map[string]any{"type": "toolCall", "id": "call_1", "name": "bash", "arguments": map[string]any{"cmd": "ls"}},
			},
		}},
		session.Entry{Type: "message", Data: map[string]any{
			"role": "toolResult", "toolCallId": "call_1",
			"content": []any{map[string]any{"type": "text", "text": "file.txt"}},
		}},
		session.Entry{Type: "bash_execution", Data: map[string]any{
			"command": "ls", "output": "file.txt", "exitCode": float64(0),
		}},
	); err != nil {
		t.Fatalf("append entries: %v", err)
	}

	status, body = get(t, app, "/api/session/"+created.Data.ID+"/message?order=asc")
	if status != http.StatusOK {
		t.Fatalf("list status = %d, body: %s", status, body)
	}

	var listed struct {
		Data []map[string]any `json:"data"`
	}
	if err := json.Unmarshal(body, &listed); err != nil {
		t.Fatalf("decode messages: %v (%s)", err, body)
	}
	if len(listed.Data) != 3 {
		t.Fatalf("got %d messages, want 3 (user, assistant, shell): %s", len(listed.Data), body)
	}
	if listed.Data[0]["type"] != "user" || listed.Data[0]["text"] != "你好" {
		t.Errorf("first message = %v, want the user text", listed.Data[0])
	}

	assistant := listed.Data[1]
	if assistant["type"] != "assistant" {
		t.Fatalf("second message type = %v, want assistant", assistant["type"])
	}
	parts, _ := assistant["content"].([]any)
	if len(parts) != 3 {
		t.Fatalf("assistant has %d parts, want 3 (text, reasoning, tool): %v", len(parts), parts)
	}
	tool, _ := parts[2].(map[string]any)
	if tool["type"] != "tool" || tool["id"] != "call_1" || tool["name"] != "bash" {
		t.Errorf("tool part = %v", tool)
	}
	state, _ := tool["state"].(map[string]any)
	if state["status"] != "completed" {
		t.Errorf("tool state status = %v, want completed", state["status"])
	}
	// A completed tool carries its result as content parts, which is the field
	// the client's ToolState.Completed decodes; `output` belongs to a shell run,
	// not to a tool card.
	content, _ := state["content"].([]any)
	if len(content) == 0 {
		t.Fatalf("tool state has no content: %v", state)
	}
	first, _ := content[0].(map[string]any)
	if first["type"] != "text" || first["text"] != "file.txt" {
		t.Errorf("tool content = %v, want the merged tool result", first)
	}

	if listed.Data[2]["type"] != "shell" || listed.Data[2]["command"] != "ls" {
		t.Errorf("third message = %v, want the shell run", listed.Data[2])
	}
}

// TestProviderCreateListRemove covers the settings flow: a provider is stored
// even when its model listing cannot be fetched, listed back, and removed.
func TestProviderCreateListRemove(t *testing.T) {
	app, _ := newApp(t)
	// The settings page is not the only reader of the catalog: every open session's model picker
	// keeps the copy it loaded, so a change has to be announced or it stays stale until the page is
	// reloaded.
	events, unsubscribe := contract.SubscribeEvents()
	defer unsubscribe()

	// An unreachable base URL: the listing fails, the row must still be kept.
	status, body := post(t, app, "/api/provider", map[string]any{
		"name":        "local-openai",
		"displayName": "本地 OpenAI",
		"type":        "openai",
		"apiKey":      "sk-test",
		"baseURL":     "http://127.0.0.1:1/v1",
	})
	if status != http.StatusOK {
		t.Fatalf("create status = %d, body: %s", status, body)
	}
	var created struct {
		Data struct {
			ID   string `json:"id"`
			Name string `json:"name"`
		} `json:"data"`
	}
	if err := json.Unmarshal(body, &created); err != nil {
		t.Fatalf("decode: %v (%s)", err, body)
	}
	if created.Data.ID == "" || created.Data.ID[:4] != "prv_" {
		t.Fatalf("id = %q, want a prv_ identifier", created.Data.ID)
	}
	if created.Data.Name != "本地 OpenAI" {
		t.Errorf("name = %q, want the display name", created.Data.Name)
	}
	// Both catalogs: the model list is built from the models a provider keeps, so a picker that only
	// hears about the provider row keeps showing the models it had before the edit.
	awaitCatalogEvent(t, events, "provider.updated")
	awaitCatalogEvent(t, events, "model.updated")

	// Listed back, and the model list is empty because the provider was
	// unreachable.
	status, body = get(t, app, "/api/provider")
	if status != http.StatusOK {
		t.Fatalf("list status = %d, body: %s", status, body)
	}
	var listed struct {
		Data []struct {
			ID string `json:"id"`
		} `json:"data"`
	}
	if err := json.Unmarshal(body, &listed); err != nil {
		t.Fatalf("decode: %v (%s)", err, body)
	}
	if len(listed.Data) != 1 || listed.Data[0].ID != created.Data.ID {
		t.Fatalf("listed %d providers, want the created one: %s", len(listed.Data), body)
	}

	status, body = get(t, app, "/api/model")
	if status != http.StatusOK {
		t.Fatalf("model list status = %d, body: %s", status, body)
	}
	var models struct {
		Data []json.RawMessage `json:"data"`
	}
	if err := json.Unmarshal(body, &models); err != nil {
		t.Fatalf("decode: %v (%s)", err, body)
	}
	if len(models.Data) != 0 {
		t.Fatalf("got %d models from an unreachable provider, want 0", len(models.Data))
	}

	// Removing it empties the list.
	req, err := http.NewRequest(http.MethodDelete, "/api/provider/"+created.Data.ID, nil)
	if err != nil {
		t.Fatalf("build delete: %v", err)
	}
	recorder := httptest.NewRecorder()
	app.ServeHTTP(recorder, req)
	if recorder.Code != http.StatusNoContent {
		t.Fatalf("delete status = %d, want 204", recorder.Code)
	}
	awaitCatalogEvent(t, events, "provider.updated")
	awaitCatalogEvent(t, events, "model.updated")

	_, body = get(t, app, "/api/provider")
	if err := json.Unmarshal(body, &listed); err != nil {
		t.Fatalf("decode: %v (%s)", err, body)
	}
	if len(listed.Data) != 0 {
		t.Fatalf("got %d providers after delete, want 0", len(listed.Data))
	}
}

// awaitCatalogEvent drains the stream until one of the wanted type arrives.
func awaitCatalogEvent(t *testing.T, events <-chan map[string]any, want string) {
	t.Helper()
	deadline := time.After(time.Second)
	for {
		select {
		case event := <-events:
			if event["type"] == want {
				return
			}
		case <-deadline:
			t.Fatalf("no %s event was published", want)
		}
	}
}

// TestProviderWireAPIRoundTrip covers the settings half of the Responses feature:
// a row's wire protocol and its extra request headers survive create and come
// back in the list the editor reads.
func TestProviderWireAPIRoundTrip(t *testing.T) {
	app, _ := newApp(t)

	status, body := post(t, app, "/api/provider", map[string]any{
		"name":        "relay",
		"displayName": "中转站",
		"type":        "openai",
		"apiKey":      "sk-test",
		"baseURL":     "http://127.0.0.1:1/v1",
		"wireAPI":     "responses",
		"headers":     map[string]any{"x-openai-actor-authorization": "local-image-extension"},
	})
	if status != http.StatusOK {
		t.Fatalf("create status = %d, body: %s", status, body)
	}

	status, body = get(t, app, "/api/provider")
	if status != http.StatusOK {
		t.Fatalf("list status = %d, body: %s", status, body)
	}
	var listed struct {
		Data []struct {
			WireAPI *string           `json:"wireAPI"`
			Headers map[string]string `json:"headers"`
		} `json:"data"`
	}
	if err := json.Unmarshal(body, &listed); err != nil {
		t.Fatalf("decode: %v (%s)", err, body)
	}
	if len(listed.Data) != 1 {
		t.Fatalf("listed %d providers, want 1: %s", len(listed.Data), body)
	}
	got := listed.Data[0]
	if got.WireAPI == nil || *got.WireAPI != "responses" {
		t.Errorf("wireAPI = %v, want responses", got.WireAPI)
	}
	if got.Headers["x-openai-actor-authorization"] != "local-image-extension" {
		t.Errorf("headers = %v, want the configured header", got.Headers)
	}
}

// TestProviderWireAPIRejectsUnknownValue keeps a typo from silently falling back
// to the protocol the user did not choose.
func TestProviderWireAPIRejectsUnknownValue(t *testing.T) {
	app, _ := newApp(t)

	status, body := post(t, app, "/api/provider", map[string]any{
		"name":    "typo",
		"type":    "openai",
		"baseURL": "http://127.0.0.1:1/v1",
		"wireAPI": "respones",
	})
	if status != http.StatusBadRequest {
		t.Fatalf("create status = %d, want 400: %s", status, body)
	}
}
