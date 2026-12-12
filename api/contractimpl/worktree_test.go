package contractimpl_test

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"auth/api/contract"
	"auth/model"
	"auth/service/project"
	"auth/service/session"
)

func TestWorktreeListDiscoversExternalCheckout(t *testing.T) {
	app, main, db := newAppWithDB(t)
	linked := filepath.Join(t.TempDir(), "external checkout")
	for _, args := range [][]string{{"init", "-q"}, {"-c", "user.name=Fixture", "-c", "user.email=test@example.invalid", "commit", "--allow-empty", "-qm", "fixture"}, {"branch", "-M", "main"}, {"branch", "feature-extra"}, {"worktree", "add", "--detach", linked}} {
		if out, err := exec.Command("git", append([]string{"-C", main}, args...)...).CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v: %s", args, err, out)
		}
	}
	for _, tc := range []struct{ dir, branch string }{{main, "main"}, {linked, ""}} {
		code, body := get(t, app, "/api/vcs?location[directory]="+url.QueryEscape(tc.dir))
		var got contract.VcsGetResponseBody
		err := json.Unmarshal(body, &got)
		current := ""
		if got.Data.Branch.Current != nil {
			current = *got.Data.Branch.Current
		}
		if code != 200 || err != nil || got.Data.Provider == nil || *got.Data.Provider != "git" || current != tc.branch || string(got.Location.Directory) != tc.dir {
			t.Fatalf("vcs: %d %s (%v)", code, body, err)
		}
	}
	code, body := get(t, app, "/api/vcs/branch?search=FEATURE&limit=1&location[directory]="+url.QueryEscape(linked))
	var branches contract.VcsBranchListResponseBody
	if err := json.Unmarshal(body, &branches); code != 200 || err != nil || len(branches.Data) != 1 || branches.Data[0] != "feature-extra" {
		t.Fatalf("branches: %d %s (%v)", code, body, err)
	}

	row, err := project.Resolve(db, main)
	if err != nil {
		t.Fatal(err)
	}
	code, body = get(t, app, "/api/worktree?projectID="+row.ID)
	if code != http.StatusOK {
		t.Fatalf("list: %d %s", code, body)
	}
	var rows contract.WorktreeList
	if err := json.Unmarshal(body, &rows); err != nil {
		t.Fatal(err)
	}
	if len(rows) != 2 || string(rows[0].Directory) != main || string(rows[1].Directory) != linked || rows[0].Strategy != nil || rows[1].Strategy != nil {
		t.Fatalf("unexpected worktrees: %s", body)
	}
	if code, body := get(t, app, "/api/worktree?projectID=missing"); code != http.StatusNotFound {
		t.Fatalf("missing project: %d %s", code, body)
	}
	events, cancel := contract.SubscribeEvents()
	defer cancel()
	if code, body := post(t, app, "/api/worktree/refresh", map[string]string{"projectID": row.ID}); code != http.StatusNoContent {
		t.Fatalf("refresh: %d %s", code, body)
	}
	select {
	case event := <-events:
		if event["type"] != "worktree.updated" || event["data"].(map[string]any)["projectID"] != row.ID {
			t.Fatalf("unexpected refresh event: %#v", event)
		}
	case <-time.After(time.Second):
		t.Fatal("refresh did not publish worktree.updated")
	}
	if code, body := post(t, app, "/api/worktree/refresh", map[string]string{"projectID": "missing"}); code != http.StatusNotFound {
		t.Fatalf("refresh missing project: %d %s", code, body)
	}
}

func TestVcsInitPersistsGitProject(t *testing.T) {
	app, dir, db := newAppWithDB(t)
	outside := t.TempDir()
	if status, body := post(t, app, "/api/vcs/init?location[directory]="+url.QueryEscape(outside), nil); status != http.StatusNoContent {
		t.Fatalf("initialize outside file root: %d %s", status, body)
	}
	if _, err := os.Stat(filepath.Join(outside, ".git")); err != nil {
		t.Fatalf("outside directory was not initialized: %v", err)
	}
	path := "/api/vcs/init?provider=git&location[directory]=" + url.QueryEscape(dir)
	if status, body := post(t, app, path, nil); status != http.StatusNoContent {
		t.Fatalf("initialize: %d %s", status, body)
	}
	row, err := project.Get(db, project.ID(dir))
	if err != nil || row.Vcs != "git" {
		t.Fatalf("project not updated: %v %v", row, err)
	}
	if status, body := post(t, app, path, nil); status != http.StatusConflict {
		t.Fatalf("reinitialize: %d %s", status, body)
	}
}

func TestManagedWorktreeLifecycle(t *testing.T) {
	app, root, db := newAppWithDB(t)
	git := func(dir string, args ...string) string {
		t.Helper()
		out, err := exec.Command("git", append([]string{"-C", dir}, args...)...).CombinedOutput()
		if err != nil {
			t.Fatalf("git %v: %v: %s", args, err, out)
		}
		return strings.TrimSpace(string(out))
	}
	git(root, "init", "-q")
	git(root, "-c", "user.name=Fixture", "-c", "user.email=test@example.invalid", "commit", "--allow-empty", "-qm", "fixture")
	git(root, "branch", "start-here")
	git(root, "-c", "user.name=Fixture", "-c", "user.email=test@example.invalid", "commit", "--allow-empty", "-qm", "later")
	proj, err := project.Resolve(db, root)
	if err != nil {
		t.Fatal(err)
	}
	if err := db.AutoMigrate(&model.TurnSnapshot{}); err != nil {
		t.Fatal(err)
	}
	code, body := post(t, app, "/api/worktree", map[string]string{"projectID": proj.ID, "branch": "start-here"})
	if code != 200 {
		t.Fatalf("create: %d %s", code, body)
	}
	var created contract.WorktreeInfo
	if err := json.Unmarshal(body, &created); err != nil {
		t.Fatal(err)
	}
	dir := string(created.Directory)
	if git(dir, "rev-parse", "HEAD") != git(root, "rev-parse", "start-here") || git(dir, "rev-parse", "--abbrev-ref", "HEAD") != "HEAD" {
		t.Fatal("wrong starting point")
	}
	code, body = get(t, app, "/api/worktree?projectID="+proj.ID)
	if code != 200 || !strings.Contains(string(body), `"strategy":"git"`) {
		t.Fatalf("managed list: %d %s", code, body)
	}
	s, err := session.Create(db, session.CreateInput{Directory: root, Title: "Worktree fixture"})
	if err != nil {
		t.Fatal(err)
	}
	if err := db.AutoMigrate(&model.SessionInboxModel{}); err != nil {
		t.Fatal(err)
	}
	history := model.SessionEntryModel{ID: "history-fixture", SessionID: s.ID, Type: "message", Seq: 1, Data: `{"content":"keep history"}`}
	if err := db.Create(&history).Error; err != nil {
		t.Fatal(err)
	}
	move := func(dir string) int {
		code, _ := post(t, app, "/api/session/"+s.ID+"/move", map[string]string{"directory": dir})
		return code
	}
	remove := func(dir string) int {
		raw, _ := json.Marshal(map[string]any{"projectID": proj.ID, "directory": dir, "force": false})
		q := httptest.NewRequest(http.MethodDelete, "/api/worktree", bytes.NewReader(raw))
		q.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		app.ServeHTTP(w, q)
		return w.Code
	}
	forceRemove := func(dir string) int {
		raw, _ := json.Marshal(map[string]any{"projectID": proj.ID, "directory": dir, "force": true})
		q := httptest.NewRequest(http.MethodDelete, "/api/worktree", bytes.NewReader(raw))
		q.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		app.ServeHTTP(w, q)
		return w.Code
	}
	pending := model.SessionInboxModel{SessionID: s.ID, ID: "pending-move-fixture", Type: "user", Delivery: "queue", Status: model.SessionInboxPending, Payload: "{}"}
	if err := db.Create(&pending).Error; err != nil {
		t.Fatal(err)
	}
	if code := move(dir); code != 409 {
		t.Fatalf("migration with pending input: %d", code)
	}
	if err := db.Delete(&pending).Error; err != nil {
		t.Fatal(err)
	}
	if code := move(t.TempDir()); code != 409 {
		t.Fatalf("cross-project move: %d", code)
	}
	if code := move(dir); code != 204 {
		t.Fatalf("move to linked: %d", code)
	}
	saved, err := session.Get(db, s.ID)
	if err != nil || saved.Directory != dir || saved.ProjectID != proj.ID {
		t.Fatalf("move not persisted: %v %v", saved, err)
	}
	if code, body := post(t, app, "/api/session/"+s.ID+"/shell", map[string]string{"id": "sh_worktree_pwd", "command": "pwd"}); code != 204 {
		t.Fatalf("shell start: %d %s", code, body)
	}
	deadline := time.Now().Add(5 * time.Second)
	for {
		code, body := get(t, app, "/api/shell/sh_worktree_pwd")
		var info contract.ShellGetResponseBody
		if err := json.Unmarshal(body, &info); code != 200 || err != nil {
			t.Fatalf("shell status: %d %s (%v)", code, body, err)
		}
		if info.Data.Status == "exited" {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("pwd did not exit")
		}
		time.Sleep(10 * time.Millisecond)
	}
	code, body = get(t, app, "/api/shell/sh_worktree_pwd/output")
	var output contract.ShellOutputResponseBody
	if err := json.Unmarshal(body, &output); code != 200 || err != nil || filepath.Clean(strings.TrimSpace(output.Data.Output)) != dir {
		t.Fatalf("pwd in moved session: %d %s (%v)", code, body, err)
	}

	var preserved model.SessionEntryModel
	if err := db.First(&preserved, "id = ?", history.ID).Error; err != nil || preserved.Data != history.Data || preserved.SessionID != s.ID {
		t.Fatalf("move altered history: %+v %v", preserved, err)
	}
	for target, text := range map[string]string{root: "main-checkout-only", dir: "linked-checkout-only"} {
		if err := os.WriteFile(filepath.Join(target, "tool-cwd-proof.txt"), []byte(text), 0600); err != nil {
			t.Fatal(err)
		}
	}
	toolResult := make(chan string, 1)
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var request struct {
			Messages []struct {
				Role    string
				Content json.RawMessage
			}
		}
		if err := json.NewDecoder(r.Body).Decode(&request); err != nil || len(request.Messages) == 0 {
			t.Errorf("bad model request: %v", err)
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		last := request.Messages[len(request.Messages)-1]
		delta := `{"role":"assistant","tool_calls":[{"index":0,"id":"call_cwd","type":"function","function":{"name":"read","arguments":"{\"path\":\"tool-cwd-proof.txt\"}"}}]}`
		finish := "tool_calls"
		if last.Role == "tool" {
			select {
			case toolResult <- string(last.Content):
			default:
			}
			delta, finish = `{"role":"assistant","content":"read complete"}`, "stop"
		}
		w.Header().Set("Content-Type", "text/event-stream")
		fmt.Fprintf(w, "data: {\"id\":\"fixture\",\"model\":\"fixture\",\"choices\":[{\"index\":0,\"delta\":%s,\"finish_reason\":%q}]}\n\ndata: [DONE]\n\n", delta, finish)
	}))
	defer upstream.Close()
	if err := db.Create(&model.ProviderModel{ID: "worktree-fixture", Name: "fixture", Type: "openai", BaseURL: upstream.URL + "/v1", APIKey: "fixture", DefaultModel: "fixture", Enabled: true}).Error; err != nil {
		t.Fatal(err)
	}
	if code, body := post(t, app, "/api/session/"+s.ID+"/prompt", map[string]string{"id": "msg_worktree_tool", "text": "Read the proof file"}); code >= 300 {
		t.Fatalf("prompt after move: %d %s", code, body)
	}
	select {
	case result := <-toolResult:
		if !strings.Contains(result, "linked-checkout-only") || strings.Contains(result, "main-checkout-only") {
			t.Fatalf("model tool used wrong checkout: %s", result)
		}
	case <-time.After(6 * time.Second):
		t.Fatal("model never received the read tool result")
	}
	deadline = time.Now().Add(6 * time.Second)
	for {
		var idle int64
		if err := db.Model(&model.SessionEntryModel{}).Where("session_id = ? AND type = ?", s.ID, "idle").Count(&idle).Error; err != nil {
			t.Fatal(err)
		}
		if idle > 0 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("model turn did not complete")
		}
		time.Sleep(10 * time.Millisecond)
	}
	if err := os.Remove(filepath.Join(dir, "tool-cwd-proof.txt")); err != nil {
		t.Fatal(err)
	}

	if code := remove(dir); code != 409 {
		t.Fatalf("referenced removal: %d", code)
	}
	if code := move(root); code != 204 {
		t.Fatalf("move back: %d", code)
	}
	file := filepath.Join(dir, "keep.txt")
	if err := os.WriteFile(file, []byte("keep"), 0600); err != nil {
		t.Fatal(err)
	}
	if code := remove(dir); code != 409 {
		t.Fatalf("dirty removal: %d", code)
	}
	if err := os.Remove(file); err != nil {
		t.Fatal(err)
	}
	external := filepath.Join(t.TempDir(), "external")
	git(root, "worktree", "add", "--detach", external)
	if code := remove(external); code != 409 {
		t.Fatalf("external removal: %d", code)
	}
	git(root, "worktree", "lock", dir)
	if code := remove(dir); code != 409 {
		t.Fatalf("locked removal: %d", code)
	}
	git(root, "worktree", "unlock", dir)
	git(dir, "-c", "user.name=Fixture", "-c", "user.email=test@example.invalid", "commit", "--allow-empty", "-qm", "unique")
	if code := remove(dir); code != 409 {
		t.Fatalf("unreferenced HEAD removal: %d", code)
	}
	git(dir, "branch", "preserve-work")
	if code := remove(dir); code != 204 {
		t.Fatalf("clean removal: %d", code)
	}
	if _, err := os.Stat(dir); !os.IsNotExist(err) {
		t.Fatalf("checkout still exists: %v", err)
	}
	// Verify force=true removes a dirty managed worktree.
	code, body = post(t, app, "/api/worktree", map[string]string{"projectID": proj.ID, "branch": "start-here"})
	if code != 200 {
		t.Fatalf("create second worktree: %d %s", code, body)
	}
	var second contract.WorktreeInfo
	if err := json.Unmarshal(body, &second); err != nil {
		t.Fatal(err)
	}
	dirtyDir := string(second.Directory)
	if err := os.WriteFile(filepath.Join(dirtyDir, "dirty.txt"), []byte("dirty"), 0600); err != nil {
		t.Fatal(err)
	}
	if code := remove(dirtyDir); code != 409 {
		t.Fatalf("dirty removal without force: %d", code)
	}
	if code := forceRemove(dirtyDir); code != 204 {
		t.Fatalf("dirty removal with force: %d", code)
	}
	if code := remove(root); code != 409 {
		t.Fatalf("main removal: %d", code)
	}
}

func TestWorktreeVCS(t *testing.T) {
	app, dir, _ := newAppWithDB(t)
	git := func(args ...string) {
		t.Helper()
		if out, err := exec.Command("git", append([]string{"-C", dir}, args...)...).CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v %s", args, err, out)
		}
	}
	write := func(name, text string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(dir, name), []byte(text), 0600); err != nil {
			t.Fatal(err)
		}
	}
	commit := func(message string) {
		git("add", "--", "tracked.txt")
		git("-c", "user.name=Fixture", "-c", "user.email=test@example.invalid", "commit", "-qm", message)
	}
	git("init", "-q")
	write("tracked.txt", "base\n")
	commit("base")
	git("branch", "base")
	write("tracked.txt", "base\ncommitted\n")
	commit("committed")
	write("tracked.txt", "base\ncommitted\nlocal\n")
	write("new file.txt", "untracked\n")
	loc := "location[directory]=" + url.QueryEscape(dir)
	code, body := get(t, app, "/api/vcs/status?"+loc)
	var status contract.VcsStatusResponseBody
	if err := json.Unmarshal(body, &status); code != 200 || err != nil || len(status.Data) != 2 {
		t.Fatalf("status: %d %s (%v)", code, body, err)
	}
	for _, tc := range []struct {
		mode         string
		count        int
		want, absent string
	}{{"working", 2, "+local", "+committed"}, {"branch", 2, "+committed", ""}, {"committed", 1, "+committed", "+local"}} {
		code, body := get(t, app, "/api/vcs/diff?mode="+tc.mode+"&base=base&"+loc)
		var diff contract.VcsDiffResponseBody
		if err := json.Unmarshal(body, &diff); code != 200 || err != nil || len(diff.Data) != tc.count || !strings.Contains(string(body), tc.want) || (tc.absent != "" && strings.Contains(string(body), tc.absent)) {
			t.Fatalf("%s: %d %s (%v)", tc.mode, code, body, err)
		}
	}
}

func TestWorktreeStartupScriptAndRollback(t *testing.T) {
	app, root, db := newAppWithDB(t)
	git := func(dir string, args ...string) {
		t.Helper()
		if out, err := exec.Command("git", append([]string{"-C", dir}, args...)...).CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v: %s", args, err, out)
		}
	}
	git(root, "init", "-q")
	git(root, "-c", "user.name=Fixture", "-c", "user.email=test@example.invalid", "commit", "--allow-empty", "-qm", "base")
	proj, err := project.Resolve(db, root)
	if err != nil {
		t.Fatal(err)
	}

	// 1. Successful startup script receives OPENCODE_WORKTREE_* and PINECODE_WORKTREE_* env vars.
	script := `printf "%s|%s|%s|%s" "$OPENCODE_WORKTREE_BASE" "$OPENCODE_WORKTREE_PATH" "$PINECODE_WORKTREE_BASE" "$PINECODE_WORKTREE_PATH" > startup-env.txt`
	if _, err := project.Update(db, project.UpdateInput{ID: proj.ID, Start: &script}); err != nil {
		t.Fatal(err)
	}
	code, body := post(t, app, "/api/worktree", map[string]string{"projectID": proj.ID, "name": "wt-ok"})
	if code != http.StatusOK {
		t.Fatalf("create with startup script: %d %s", code, body)
	}
	var created contract.WorktreeInfo
	if err := json.Unmarshal(body, &created); err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(filepath.Join(string(created.Directory), "startup-env.txt"))
	if err != nil {
		t.Fatalf("startup script did not create file: %v", err)
	}
	wantEnv := strings.Join([]string{root, string(created.Directory), root, string(created.Directory)}, "|")
	if string(raw) != wantEnv {
		t.Fatalf("startup env = %q, want %q", string(raw), wantEnv)
	}

	// 2. Failing startup script rolls back the newly created worktree (even when dirty) and DB row.
	failScript := `echo dirty > partial.txt && echo boom-startup >&2 && exit 1`
	if _, err := project.Update(db, project.UpdateInput{ID: proj.ID, Start: &failScript}); err != nil {
		t.Fatal(err)
	}
	code, body = post(t, app, "/api/worktree", map[string]string{"projectID": proj.ID, "name": "wt-fail"})
	if code != http.StatusBadRequest || !strings.Contains(string(body), "boom-startup") {
		t.Fatalf("expected 400 with startup script error, got %d %s", code, body)
	}
	failedDir := filepath.Join(filepath.Dir(string(created.Directory)), "wt-fail")
	if _, err := os.Stat(failedDir); !os.IsNotExist(err) {
		t.Fatalf("expected failed worktree %s to be rolled back, stat err=%v", failedDir, err)
	}
	var count int64
	if err := db.Model(&model.ManagedWorktree{}).Where("directory = ?", failedDir).Count(&count).Error; err != nil || count != 0 {
		t.Fatalf("expected no ManagedWorktree row after rollback, count=%d err=%v", count, err)
	}
}

func TestWorktreeRemoveArchivedSessionAndForceOrphan(t *testing.T) {
	app, root, db := newAppWithDB(t)
	git := func(dir string, args ...string) {
		t.Helper()
		if out, err := exec.Command("git", append([]string{"-C", dir}, args...)...).CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v: %s", args, err, out)
		}
	}
	git(root, "init", "-q")
	git(root, "-c", "user.name=Fixture", "-c", "user.email=test@example.invalid", "commit", "--allow-empty", "-qm", "base")
	proj, err := project.Resolve(db, root)
	if err != nil {
		t.Fatal(err)
	}

	deleteWorktree := func(dir string, force bool) (int, string) {
		raw, _ := json.Marshal(map[string]any{"projectID": proj.ID, "directory": dir, "force": force})
		q := httptest.NewRequest(http.MethodDelete, "/api/worktree", bytes.NewReader(raw))
		q.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		app.ServeHTTP(w, q)
		return w.Code, w.Body.String()
	}

	// 1. Archived session pointing to worktree must NOT block non-force removal.
	code, body := post(t, app, "/api/worktree", map[string]string{"projectID": proj.ID, "name": "wt-archived"})
	if code != http.StatusOK {
		t.Fatalf("create wt-archived: %d %s", code, body)
	}
	var wtArchived contract.WorktreeInfo
	if err := json.Unmarshal(body, &wtArchived); err != nil {
		t.Fatal(err)
	}
	archivedSession, err := session.Create(db, session.CreateInput{Directory: string(wtArchived.Directory), Title: "Archived"})
	if err != nil {
		t.Fatal(err)
	}
	if err := db.Model(&model.SessionModel{}).Where("id = ?", archivedSession.ID).Update("time_archived", time.Now().UnixMilli()).Error; err != nil {
		t.Fatal(err)
	}
	if code, msg := deleteWorktree(string(wtArchived.Directory), false); code != http.StatusNoContent {
		t.Fatalf("archived session should not block non-force delete: %d %s", code, msg)
	}

	// 2. Active session blocks non-force delete, but force=true removes it cleanly.
	code, body = post(t, app, "/api/worktree", map[string]string{"projectID": proj.ID, "name": "wt-active"})
	if code != http.StatusOK {
		t.Fatalf("create wt-active: %d %s", code, body)
	}
	var wtActive contract.WorktreeInfo
	if err := json.Unmarshal(body, &wtActive); err != nil {
		t.Fatal(err)
	}
	if _, err := session.Create(db, session.CreateInput{Directory: string(wtActive.Directory), Title: "Active"}); err != nil {
		t.Fatal(err)
	}
	if code, _ := deleteWorktree(string(wtActive.Directory), false); code != http.StatusConflict {
		t.Fatalf("active session should block non-force delete, got %d", code)
	}
	if code, msg := deleteWorktree(string(wtActive.Directory), true); code != http.StatusNoContent {
		t.Fatalf("force=true should remove active-session worktree: %d %s", code, msg)
	}

	// 3. Orphan cleanup under force=true when main repository directory was removed on disk.
	mainDir := filepath.Join(t.TempDir(), "orphan-main")
	if err := os.MkdirAll(mainDir, 0755); err != nil {
		t.Fatal(err)
	}
	git(mainDir, "init", "-q")
	git(mainDir, "-c", "user.name=Fixture", "-c", "user.email=test@example.invalid", "commit", "--allow-empty", "-qm", "base")
	orphanProj, err := project.Resolve(db, mainDir)
	if err != nil {
		t.Fatal(err)
	}
	orphanDir := filepath.Join(t.TempDir(), "orphan-wt")
	git(mainDir, "worktree", "add", "--detach", orphanDir)
	if err := db.Create(&model.ManagedWorktree{Directory: orphanDir, ProjectID: orphanProj.ID, Token: "tok-orphan"}).Error; err != nil {
		t.Fatal(err)
	}
	// Delete the main repo directory to simulate an orphaned managed worktree.
	if err := os.RemoveAll(mainDir); err != nil {
		t.Fatal(err)
	}
	raw, _ := json.Marshal(map[string]any{"projectID": orphanProj.ID, "directory": orphanDir, "force": true})
	req := httptest.NewRequest(http.MethodDelete, "/api/worktree", bytes.NewReader(raw))
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	app.ServeHTTP(rec, req)
	if rec.Code != http.StatusNoContent {
		t.Fatalf("force orphan cleanup: %d %s", rec.Code, rec.Body.String())
	}
	if _, err := os.Stat(orphanDir); !os.IsNotExist(err) {
		t.Fatalf("orphan directory still exists: %v", err)
	}
}
