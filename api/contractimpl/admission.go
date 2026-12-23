package contractimpl

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"mime"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	piagent "github.com/PaienNate/pineagent"
	"github.com/PaienNate/pineagent/skills"

	"github.com/thejerf/suture/v4"

	"auth/api/contract"
	"auth/internal/core/goal"
	hookspkg "auth/internal/core/hooks"
	fsTools "auth/internal/workspace/tools/fs"
	"auth/model"
	"auth/service/session"

	"github.com/danielgtaylor/huma/v2"
	"gorm.io/gorm"
)

const maxFileBytes = 20 << 20

// openScoped resolves through os.Root so a symlink cannot take a read outside the workspace.
func openScoped(root *os.Root, directory, path string) (*os.File, error) {
	if filepath.IsAbs(path) {
		rel, err := filepath.Rel(directory, path)
		if err != nil {
			return nil, err
		}
		path = rel
	}
	if !filepath.IsLocal(path) {
		return nil, errors.New("path is outside workspace")
	}
	return root.Open(path)
}

func isASCIILetter(c byte) bool {
	return ('a' <= c && c <= 'z') || ('A' <= c && c <= 'Z')
}

func isWindowsDrive(s string) bool {
	return len(s) == 2 && isASCIILetter(s[0]) && s[1] == ':'
}

func localFileURIPath(u *url.URL) (string, error) {
	return localFileURIPathForOS(u, runtime.GOOS)
}

func localFileURIPathForOS(u *url.URL, goos string) (string, error) {
	if u == nil {
		return "", errors.New("invalid local file URI")
	}
	host := u.Host
	p := u.Path
	if goos == "windows" {
		switch {
		case host == "" || strings.EqualFold(host, "localhost"):
			// RFC 8089: file:///C:/foo or file://localhost/C:/foo parses u.Path as "/C:/foo".
			if len(p) >= 3 && p[0] == '/' && isWindowsDrive(p[1:3]) && (len(p) == 3 || p[3] == '/' || p[3] == '\\') {
				p = p[1:]
			}
		case isWindowsDrive(host):
			// Tolerate non-standard file://C:/foo where u.Host is "C:" and u.Path is "/foo".
			if p != "" && p[0] != '/' && p[0] != '\\' {
				return "", errors.New("invalid local file URI")
			}
			p = host + p
		default:
			return "", errors.New("invalid local file URI")
		}
		return strings.ReplaceAll(p, "/", `\`), nil
	}
	if host != "" && !strings.EqualFold(host, "localhost") {
		return "", errors.New("invalid local file URI")
	}
	return p, nil
}
func (d Deps) prepareFile(dir string, f contract.PromptInputFileAttachment) (contract.PromptFileAttachment, error) {
	out := contract.PromptFileAttachment{Name: f.Name, Mention: f.Mention, Description: f.Description}
	var data []byte
	var err error
	var selection *url.URL
	switch {
	case strings.HasPrefix(f.URI, "data:"):
		header, body, ok := strings.Cut(f.URI[5:], ",")
		if !ok {
			return out, errors.New("invalid data URI")
		}
		kind, encoding, _ := strings.Cut(header, ";")
		out.Mime = kind
		if kind == "" {
			out.Mime = "text/plain"
		}
		if len(body) > base64.StdEncoding.EncodedLen(maxFileBytes) {
			return out, errors.New("attachment too large")
		}
		if encoding == "base64" {
			data, err = base64.StdEncoding.DecodeString(body)
		} else {
			var text string
			text, err = url.PathUnescape(body)
			data = []byte(text)
		}
		out.Source = map[string]string{"type": "inline"}
	case strings.HasPrefix(f.URI, "file:"):
		u, e := url.Parse(f.URI)
		if e != nil {
			return out, errors.New("invalid local file URI")
		}
		localPath, e := localFileURIPath(u)
		if e != nil {
			return out, e
		}
		base, path := dir, localPath
		var root *os.Root
		rel, upload := uploadRelative(path)
		if upload {
			base, e = privateUploads()
			if e != nil {
				return out, e
			}
			path = rel
			root, e = os.OpenRoot(base)
		} else {
			root, e = d.fileRoot(dir)
		}
		if e != nil {
			return out, e
		}
		defer root.Close()
		file, e := openScoped(root, base, path)
		if e != nil {
			return out, e
		}
		defer file.Close()
		info, e := file.Stat()
		if e != nil {
			return out, e
		}
		if !info.Mode().IsRegular() {
			return out, errors.New("attachment must be a regular file")
		}
		if info.Size() > maxFileBytes {
			return out, errors.New("attachment too large")
		}
		data, err = io.ReadAll(io.LimitReader(file, maxFileBytes+1))
		if err != nil {
			return out, err
		}
		name := filepath.Base(localPath)
		if out.Name == nil {
			out.Name = &name
		}
		out.Mime, _, _ = mime.ParseMediaType(mime.TypeByExtension(filepath.Ext(name)))
		if sniff := http.DetectContentType(data); strings.HasPrefix(sniff, "image/") {
			out.Mime = sniff
		}
		if u.RawQuery != "" {
			selection = u
		}
		if out.Mime == "" && utf8.Valid(data) {
			out.Mime = "text/plain"
		}
		out.Source = map[string]string{"type": "uri", "uri": f.URI}
		if upload {
			out.Source = map[string]string{"type": "inline"}
		}
	default:
		return out, errors.New("unsupported attachment URI")
	}
	if err != nil {
		return out, err
	}
	if len(data) > maxFileBytes {
		return out, errors.New("attachment too large")
	}
	if strings.HasPrefix(out.Mime, "image/") {
		if selection != nil {
			return out, errors.New("line selection requires a text attachment")
		}
		data, out.Mime, err = fsTools.PrepareImageForModel(data)
		if err != nil {
			return out, err
		}
	} else if strings.EqualFold(out.Mime, "application/pdf") || http.DetectContentType(data) == "application/pdf" ||
		!utf8.Valid(data) || bytes.IndexByte(data, 0) >= 0 {
		return out, fmt.Errorf("model transport does not support %s attachments", out.Mime)
	}
	if selection != nil {
		data, err = selectFileLines(data, selection)
		if err != nil {
			return out, err
		}
	}
	out.Data = contract.PromptBase64(base64.StdEncoding.EncodeToString(data))
	return out, nil
}
func selectFileLines(data []byte, u *url.URL) ([]byte, error) {
	q, err := url.ParseQuery(u.RawQuery)
	if err != nil || len(q) != 2 || len(q["start"]) != 1 || len(q["end"]) != 1 {
		return nil, errors.New("invalid file selection")
	}
	start, e1 := strconv.Atoi(q.Get("start"))
	end, e2 := strconv.Atoi(q.Get("end"))
	if e1 != nil || e2 != nil || start < 1 || end < start {
		return nil, errors.New("invalid file selection")
	}
	lines := strings.Split(string(data), "\n")
	if lines[len(lines)-1] == "" {
		lines = lines[:len(lines)-1]
	}
	if end > len(lines) {
		return nil, errors.New("file selection exceeds line count")
	}
	selected := make([]string, 0, end-start+1)
	for _, line := range lines[start-1 : end] {
		selected = append(selected, strings.TrimSuffix(line, "\r"))
	}
	return []byte(strings.Join(selected, "\n")), nil
}

func (d Deps) preparePayload(row *model.SessionModel, req contract.SessionPromptRequestBody) (contract.SessionInboxUserPayload, error) {
	p := contract.SessionInboxUserPayload{Text: req.Text, Metadata: jsonValues(req.Metadata), Agents: req.Agents}
	team, bound := agentConfig().Team(row.Team)
	if row.Team != "" && !bound {
		return p, humaNotFound("team not found: " + row.Team)
	}
	totalBytes := 0
	for _, f := range req.Files {
		file, err := d.prepareFile(row.Directory, f)
		if err != nil {
			return p, humaBadRequest(err.Error())
		}
		encoded := string(file.Data)
		padding := len(encoded) - len(strings.TrimRight(encoded, "="))
		totalBytes += base64.StdEncoding.DecodedLen(len(encoded)) - padding
		if totalBytes > maxFileBytes {
			return p, humaBadRequest("combined attachments too large")
		}
		p.Files = append(p.Files, file)
	}
	if len(req.Skills) > 0 {
		all := availableSkills(row.Directory)
		if bound {
			all = skills.Only(all, team.Leadership.Scope.Skills)
		}
		for _, s := range req.Skills {
			skill, ok := skills.Find(all, string(s.ID))
			if !ok {
				return p, humaBadRequest("unknown or disabled skill: " + string(s.ID))
			}
			p.Skills = append(p.Skills, contract.PromptSkillAttachment{ID: s.ID, Name: contract.SkillName(skill.Name), Text: &skill.Content, Mention: s.Mention})
		}
	}
	if strings.TrimSpace(p.Text) == "" && len(p.Files)+len(p.Skills)+len(p.Agents) == 0 {
		return p, humaBadRequest("empty prompt")
	}
	return p, nil
}
func promptMessage(p contract.SessionInboxUserPayload, created int64) (piagent.UserMessage, error) {
	m := piagent.UserMessage{Content: piagent.UserText(p.Text), Timestamp: created}
	if len(p.Files)+len(p.Agents)+len(p.Skills) == 0 {
		return m, nil
	}
	blocks := piagent.UserBlocks{piagent.TextContent{Text: p.Text}}
	for _, a := range p.Agents {
		blocks = append(blocks, piagent.TextContent{Text: "\nAgent: " + a.Name})
	}
	for _, s := range p.Skills {
		if s.Text != nil {
			blocks = append(blocks, piagent.TextContent{Text: "\n" + *s.Text})
		}
	}
	for _, f := range p.Files {
		if strings.HasPrefix(f.Mime, "image/") {
			blocks = append(blocks, piagent.ImageContent{Data: string(f.Data), MIMEType: f.Mime})
			continue
		}
		raw, err := base64.StdEncoding.DecodeString(string(f.Data))
		if err != nil {
			return m, err
		}
		if uri := promptFileSourceURI(f.Source); uri != "" {
			name := ""
			if f.Name != nil {
				name = *f.Name
			}
			blocks = append(blocks, piagent.ResourceContent{
				URI:      uri,
				MIMEType: f.Mime,
				Text:     string(raw),
				Name:     name,
			})
			continue
		}
		blocks = append(blocks, piagent.TextContent{Text: "\n" + string(raw)})
	}
	m.Content = blocks
	return m, nil
}

func promptFileSourceURI(src contract.PromptFileSource) string {
	switch m := src.(type) {
	case map[string]string:
		return strings.TrimSpace(m["uri"])
	case map[string]any:
		if u, ok := m["uri"].(string); ok {
			return strings.TrimSpace(u)
		}
	}
	return ""
}
func (d Deps) sessionPrompt(ctx context.Context, in any) (any, error) {
	// The prompt states the user's language, and this header is the only place
	// the server ever learns it.
	if request, ok := ctx.(interface{ Header(string) string }); ok {
		ctx = withPreferredLanguage(ctx, request.Header("Accept-Language"))
	}
	req, ok := in.(*contract.SessionPromptRequest)
	if !ok {
		return nil, humaBadRequest("invalid prompt")
	}
	db, err := d.db()
	if err != nil {
		return nil, err
	}
	sid := string(req.SessionID)
	row, err := d.sessionAt(db, sid)
	if err != nil {
		return nil, err
	}
	if args, ok := goalPrefix(req.Body.Text); ok {
		res, err := d.goalCommand(db, sid, args)
		if err != nil {
			return nil, err
		}
		text := "No active goal."
		if g := res.Body.Data; g != nil {
			text = strings.TrimSpace(g.Status + ": " + g.Objective + " " + g.Reason)
		}
		return d.finishSlashPrompt(sid, req.Body.ID, "goal", text), nil
	}
	if args, ok := prewalkPrefix(req.Body.Text); ok {
		notice, followUp, err := d.prewalkCommandWithPrompt(db, sid, args)
		if err != nil {
			return nil, err
		}
		if followUp == "" {
			return d.finishSlashPrompt(sid, req.Body.ID, "prewalk", notice), nil
		}
		publishCommandNotice(sid, "prewalk", notice)
		body := req.Body
		body.Text = followUp
		return d.admitUserPrompt(ctx, db, row, body)
	}
	if args, ok := planPrefix(req.Body.Text); ok {
		text, err := d.planCommand(db, sid, args)
		if err != nil {
			return nil, err
		}
		return d.finishSlashPrompt(sid, req.Body.ID, "plan", text), nil
	}

	return d.admitUserPrompt(ctx, db, row, req.Body)
}

func (d Deps) admitUserPrompt(ctx context.Context, db *gorm.DB, row *model.SessionModel, body contract.SessionPromptRequestBody) (*contract.SessionPromptResponse, error) {
	sid := row.ID
	// An operator may refuse a prompt before it is queued. Refusing here, ahead of
	// admission, is what makes it a refusal rather than a silent drop: the prompt
	// never enters the inbox, so the reader keeps their text and reads why it was
	// stopped. The hook cannot add context on this event — there is no turn yet to
	// attach it to, and rewriting what the reader typed is not this event's job.
	if refused, why := refusedByHook(ctx, turnHooks(row.Directory), hookspkg.EventUserPromptSubmit, hookspkg.Input{
		SessionID:  sid,
		ProjectDir: row.Directory,
		Prompt:     body.Text,
	}); refused {
		return nil, huma.NewError(http.StatusForbidden, why)
	}

	p, err := d.preparePayload(row, body)
	if err != nil {
		return nil, err
	}
	id := newMessageID()
	if body.ID != nil {
		id = string(*body.ID)
	}
	delivery := contract.SessionInboxDeliverySteer
	if body.Delivery != nil {
		delivery = *body.Delivery
	}
	if delivery != "queue" && delivery != "steer" {
		return nil, humaBadRequest("invalid delivery")
	}
	raw, err := json.Marshal(p)
	if err != nil {
		return nil, err
	}
	var payload map[string]any
	if err = json.Unmarshal(raw, &payload); err != nil {
		return nil, err
	}
	canonical, err := json.Marshal(payload)
	if err != nil {
		return nil, err
	}
	created := time.Now().UnixMilli()
	// Serialize reconciliation and insertion, not model execution.
	d.Runs.admissions.Lock()
	current, readErr := d.sessionAt(db, sid)
	if readErr != nil || current.Directory != row.Directory {
		d.Runs.admissions.Unlock()
		if readErr != nil {
			return nil, readErr
		}
		return nil, huma.Error409Conflict("session moved while the prompt was prepared; retry in the new location")
	}
	var existing model.SessionInboxModel
	q := db.Where("session_id = ? AND id = ?", sid, id).Limit(1).Find(&existing)
	switch {
	case q.Error != nil:
		err = q.Error
	case q.RowsAffected == 0:
		err = inboxAdmit(db, sid, id, "user", delivery, created, payload)
	case existing.Type != "user" || existing.Payload != string(canonical):
		err = huma.Error409Conflict("prompt ID already used")
	default:
		created = existing.Created
		delivery = contract.SessionInboxDelivery(existing.Delivery)
	}
	d.Runs.admissions.Unlock()
	if err != nil {
		return nil, err
	}
	if delivery == contract.SessionInboxDeliverySteer {
		if active := d.Runs.active(sid); active != nil {
			active.notifySteer()
		}
	}
	if body.Resume == nil || *body.Resume {
		d.wakePrompts(context.WithoutCancel(ctx), db, sid)
	}
	out := admittedPrompt(id, sid, delivery, p.Text, created)
	out.Body.Data.Payload = p
	return out, nil
}

// A wake during the worker's final empty read must schedule another inspection.
func (d Deps) wakePrompts(ctx context.Context, db *gorm.DB, sid string) {
	r := d.Runs
	r.mu.Lock()
	delete(r.afterStop, sid)
	if _, running := r.workers[sid]; running {
		r.workers[sid] = true
		r.mu.Unlock()
		return
	}
	r.workers[sid] = false
	r.mu.Unlock()
	d.startTurnWorker(ctx, db, sid)
}

// turnService runs one session's prompt drain inside the supervisor tree.
// Serve returns ErrDoNotRestart once the queue is drained, so a finished worker
// stops instead of being restarted; a panic in the drain is recovered by suture
// and restarted, instead of taking the process down.
type turnService struct {
	name string
	fn   func(context.Context) error
}

func (s turnService) String() string { return s.name }

func (s turnService) Serve(ctx context.Context) error {
	if err := s.fn(ctx); err != nil {
		return err
	}
	return suture.ErrDoNotRestart
}

// startTurnWorker runs the session's prompt drain under its own child
// supervisor, and falls back to a plain goroutine with its own recover when the
// caller built Deps without a root supervisor (tests).
func (d Deps) startTurnWorker(ctx context.Context, db *gorm.DB, sid string) {
	worker := turnService{
		name: "session-turn-" + sid,
		fn: func(runCtx context.Context) error {
			return d.runTurnWorker(runCtx, db, sid)
		},
	}
	sup := d.Supervisor
	if sup == nil {
		go func() {
			defer func() {
				if recovered := recover(); recovered != nil {
					log.Printf("session %s execution worker panicked: %v", sid, recovered)
				}
			}()
			_ = worker.Serve(ctx)
		}()
		return
	}
	child := suture.NewSimple(worker.name)
	child.Add(worker)
	token := sup.Add(child)

	r := d.Runs
	r.mu.Lock()
	if _, alive := r.workers[sid]; !alive {
		// The session was settled or abandoned while the subtree was starting;
		// nobody else will tear it down.
		r.mu.Unlock()
		_ = sup.Remove(token)
		return
	}
	r.workerSups[sid] = token
	r.mu.Unlock()
}

// runTurnWorker drains the session's queue until it is empty. A cancelled drain
// is not a turn failure: Stop marks the turn and closes it itself.
func (d Deps) runTurnWorker(ctx context.Context, db *gorm.DB, sid string) error {
	r := d.Runs
	for {
		err := d.drivePrompts(ctx, db, sid)
		if err != nil && !errors.Is(err, context.Canceled) {
			log.Printf("session %s execution: %v", sid, err)
			contract.PublishTypedEvent("session.execution.failed", failureEvent(sid, err.Error()))
		}
		r.mu.Lock()
		if !r.workers[sid] {
			delete(r.workers, sid)
			delete(r.afterStop, sid)
			r.mu.Unlock()
			r.detachTurnWorker(sid)
			return nil
		}
		r.workers[sid] = false
		r.mu.Unlock()
	}
}
func (d Deps) drivePrompts(ctx context.Context, db *gorm.DB, sid string) error {
	releaseGate, err := d.Runs.acquireGate(ctx, sid)
	if err != nil {
		return err
	}
	defer releaseGate()
	for {
		pending, err := inboxPending(db, sid)
		if err != nil {
			return err
		}
		reach := d.Runs.reach(sid, "input")
		if reach == "paused" {
			return nil
		}
		g, err := goal.Latest(db, sid)
		if err != nil {
			return err
		}
		if g != nil && (g.Status != "active" || g.Boot != d.goalStore().Boot) {
			g = nil
		}
		user := len(plan(pending, reach).Prompts) > 0
		if !user && (g == nil || len(pending) > 0) {
			return nil
		}
		w := goalWork{state: g, synthetic: !user, kind: "kickoff"}
		if !user {
			w.kind = g.NextKind()
			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-time.After(250 * time.Millisecond):
			}
		}
		if err := d.executePrompts(ctx, db, sid, &w); err != nil {
			retryGoal := false
			if g != nil {
				w.outcome = "failed"
				w.failure = err.Error()
				w.cause = err
				if saveErr := d.finishGoal(ctx, db, sid, &w); saveErr != nil {
					return errors.Join(err, saveErr)
				}
				retryGoal = w.kind != "wrapup" && goal.FailurePolicy(err, g.Failures) == "retry"
			}
			idleID := newMessageID()
			now := time.Now().UnixMilli()
			_ = session.Append(db, sid, session.Entry{
				ID:      idleID,
				Type:    "idle",
				Data:    map[string]any{"outcome": "failed", "error": structuredFailure(err.Error())},
				Created: now,
			})
			_ = db.Model(&model.SessionModel{}).Where("id = ?", sid).Updates(map[string]any{
				"time_idle": now,
				"outcome":   "failed",
			}).Error
			log.Printf("session %s execution: %v", sid, err)
			contract.PublishEvent(map[string]any{
				"id":      "evt_" + strings.TrimPrefix(idleID, "msg_"),
				"type":    "session.execution.failed",
				"created": now,
				"data":    failureEvent(sid, err.Error()),
			})
			if retryGoal {
				continue
			}
			return nil
		}
		if w.outcome != "" && g != nil {
			if err := d.finishGoal(ctx, db, sid, &w); err != nil {
				// executePrompts already persisted idle and published the terminal execution event;
				// log finishGoal failure instead of emitting a duplicate unpersisted execution.failed.
				log.Printf("session %s finishGoal: %v", sid, err)
				return nil
			}
		}
	}
}

func (d Deps) claimPrompts(db *gorm.DB, sid, reach string) ([]piagent.AgentMessage, error) {
	msgs, _, err := d.claimPromptsWithIDs(db, sid, reach)
	return msgs, err
}

func (d Deps) claimPromptsWithIDs(db *gorm.DB, sid, reach string) ([]piagent.AgentMessage, []string, error) {
	reach = d.Runs.reach(sid, reach)
	if reach == "paused" {
		return nil, nil, nil
	}
	type deliveredSynthetic struct {
		id      string
		created int64
		payload contract.SessionInboxSyntheticPayload
	}
	var msgs []piagent.AgentMessage
	var ids []string
	var synthetics []deliveredSynthetic
	err := db.Transaction(func(tx *gorm.DB) error {
		pending, err := inboxPending(tx, sid)
		if err != nil {
			return err
		}
		for _, item := range plan(pending, reach).Prompts {
			payload, err := json.Marshal(item.Payload)
			if err != nil {
				return err
			}
			deliveredAt := time.Now().UnixMilli()
			var (
				m          piagent.AgentMessage
				recordKey  string
				synthEntry *deliveredSynthetic
			)
			if item.Type == "synthetic" {
				var sp contract.SessionInboxSyntheticPayload
				if err = json.Unmarshal(payload, &sp); err != nil {
					return err
				}
				m = piagent.UserMessage{Content: piagent.UserText(sp.Text), Timestamp: deliveredAt}
				recordKey = "syntheticPayload"
				synthEntry = &deliveredSynthetic{id: item.ID, created: deliveredAt, payload: sp}
			} else {
				var p contract.SessionInboxUserPayload
				if err = json.Unmarshal(payload, &p); err != nil {
					return err
				}
				m, err = promptMessage(p, deliveredAt)
				if err != nil {
					return err
				}
				recordKey = "promptPayload"
			}
			encoded, err := piagent.EncodeAgentMessage(m)
			if err != nil {
				return err
			}
			var record map[string]json.RawMessage
			if err = json.Unmarshal(encoded, &record); err != nil {
				return err
			}
			record[recordKey] = payload
			q := tx.Model(&model.SessionInboxModel{}).Where("session_id = ? AND id = ? AND status = ?", sid, item.ID, model.SessionInboxPending).Update("status", model.SessionInboxDelivered)
			if q.Error != nil {
				return q.Error
			}
			if q.RowsAffected == 0 {
				continue
			}
			if err = session.Append(tx, sid, session.Entry{ID: item.ID, Type: "message", Created: deliveredAt, Data: record}); err != nil {
				return err
			}
			msgs = append(msgs, m)
			ids = append(ids, item.ID)
			if synthEntry != nil {
				synthetics = append(synthetics, *synthEntry)
			}
		}
		return nil
	})
	if err != nil {
		return nil, nil, err
	}
	for _, id := range ids {
		contract.PublishTypedEvent("session.inbox.delivered", map[string]any{
			"sessionID": sid,
			"inboxID":   id,
		})
	}
	for _, s := range synthetics {
		data := map[string]any{
			"sessionID": sid,
			"text":      s.payload.Text,
		}
		if s.payload.Description != nil && *s.payload.Description != "" {
			data["description"] = *s.payload.Description
		}
		if len(s.payload.Metadata) > 0 {
			data["metadata"] = s.payload.Metadata
		}
		contract.PublishEvent(map[string]any{
			"id":      "evt_" + strings.TrimPrefix(s.id, "msg_"),
			"created": s.created,
			"type":    "session.synthetic",
			"data":    data,
		})
	}
	return msgs, ids, nil
}
