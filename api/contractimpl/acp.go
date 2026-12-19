package contractimpl

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"gorm.io/gorm"

	piagent "github.com/PaienNate/pineagent"

	"auth/api/contract"
	"auth/internal/core/goal"
	"auth/internal/core/memory"
	"auth/internal/core/permission"
	"auth/internal/host/agentconfig"
	"auth/internal/host/config"
	"auth/internal/llm"
	"auth/internal/security/shellpolicy"
	"auth/internal/workspace/mcp"
	"auth/internal/workspace/mqttbox"
	"auth/internal/workspace/redisbox"
	"auth/internal/workspace/sshbox"
	"auth/internal/workspace/tools/memorytool"
	"auth/internal/workspace/tools/mqtttool"
	"auth/internal/workspace/tools/redistool"
	"auth/internal/workspace/tools/sshtool"
	"auth/model"
	"auth/service/provider"
	"auth/service/session"
	"auth/utils"
)

// wrapACPStreamFn attaches the session's llm.Conversation metadata to every
// provider Stream call. ACP providers require Conversation (SessionID, CWD,
// Mode, PermissionMode, AskPermission) to bind a PineCode session to an ACP
// session and forward permission prompts; non-ACP providers ignore it.
func wrapACPStreamFn(base piagent.StreamFn, convFn func() llm.Conversation) piagent.StreamFn {
	return func(ctx context.Context, model piagent.ModelRef, messages []piagent.Message, opts piagent.StreamOptions) (piagent.AssistantEventStream, error) {
		if convFn != nil {
			ctx = llm.WithConversation(ctx, convFn())
		}
		return base(ctx, model, messages, opts)
	}
}

// acpToolID prefixes an ACP agent's toolCallId so it never collides with
// PineCode's own tool call IDs in SSE streams or persisted logs.
func acpToolID(rawID string) string {
	id := strings.TrimSpace(rawID)
	if id == "" {
		return ""
	}
	if strings.HasPrefix(id, "acp_") {
		return id
	}
	return "acp_" + id
}

// acpSingleLine collapses whitespace (including newlines) into single spaces
// and bounds the result at limit runes.
func acpSingleLine(s string, limit int) string {
	s = strings.Join(strings.Fields(s), " ")
	if limit > 0 {
		if r := []rune(s); len(r) > limit {
			return string(r[:limit]) + "..."
		}
	}
	return s
}

// acpShortToolName derives a clean, short, single-line tool identifier for
// generic ACP tool cards so long commands or multi-line scripts never end up
// in the tool name slot.
func acpShortToolName(title, kind, fallback string) string {
	clean := acpSingleLine(title, 0)
	if clean == "" {
		clean = acpSingleLine(fallback, 0)
	}
	for _, prefix := range []string{"Run ", "Call ", "Use "} {
		if strings.HasPrefix(clean, prefix) {
			candidate := strings.TrimSpace(strings.TrimPrefix(clean, prefix))
			if candidate != "" && !strings.ContainsAny(candidate, " \t\n\r/\\") && len([]rune(candidate)) <= 32 {
				return candidate
			}
		}
	}
	if clean != "" && !strings.ContainsAny(clean, " \t\n\r/\\") && len([]rune(clean)) <= 32 {
		return clean
	}
	k := strings.ToLower(strings.TrimSpace(kind))
	if k != "" && k != "other" && !strings.ContainsAny(k, " \t\n\r/\\") && len([]rune(k)) <= 32 {
		return k
	}
	return "acp_tool"
}

func firstNonEmptyString(m map[string]any, keys ...string) string {
	for _, k := range keys {
		if s := strings.TrimSpace(stringOf(m[k])); s != "" {
			return s
		}
	}
	return ""
}

func firstPositiveInt(m map[string]any, keys ...string) (int, bool) {
	for _, k := range keys {
		switch v := m[k].(type) {
		case float64:
			if int(v) > 0 {
				return int(v), true
			}
		case int:
			if v > 0 {
				return v, true
			}
		case int64:
			if int(v) > 0 {
				return int(v), true
			}
		case json.Number:
			if n, err := v.Int64(); err == nil && n > 0 {
				return int(n), true
			}
		}
	}
	return 0, false
}

func acpPathFromTitle(title string) string {
	clean := acpSingleLine(title, 0)
	for _, prefix := range []string{"File ", "Read ", "read ", "Edit ", "edit ", "Write ", "write "} {
		if strings.HasPrefix(clean, prefix) {
			p := strings.TrimSpace(strings.TrimPrefix(clean, prefix))
			if p != "" && !strings.Contains(p, " ") {
				return p
			}
		}
	}
	return ""
}

func acpEditDiffStrings(m map[string]any) (string, string) {
	oldStr := firstNonEmptyString(m, "oldString", "old_string", "Target", "target")
	newStr := firstNonEmptyString(m, "newString", "new_string", "Replacement", "replacement")
	if oldStr != "" || newStr != "" {
		return oldStr, newStr
	}
	rawEdits, ok := m["Edits"].([]any)
	if !ok {
		rawEdits, ok = m["edits"].([]any)
	}
	if !ok || len(rawEdits) == 0 {
		return "", ""
	}
	var olds, news []string
	for _, entry := range rawEdits {
		em, ok := entry.(map[string]any)
		if !ok {
			continue
		}
		if o := stringOf(em["Target"]); o != "" {
			olds = append(olds, o)
		} else if o := stringOf(em["old_string"]); o != "" {
			olds = append(olds, o)
		}
		if n := stringOf(em["Replacement"]); n != "" {
			news = append(news, n)
		} else if n := stringOf(em["new_string"]); n != "" {
			news = append(news, n)
		}
	}
	return strings.Join(olds, "\n---\n"), strings.Join(news, "\n---\n")
}

// acpCanonicalPermissionAction maps an ACP tool kind onto PineCode's canonical
// permission action so project/operator rules for edit/shell/webfetch apply
// consistently to ACP agents as well.
func acpCanonicalPermissionAction(kind string) string {
	switch strings.ToLower(strings.TrimSpace(kind)) {
	case "edit", "delete", "move":
		return "edit"
	case "execute":
		return "shell"
	case "fetch":
		return "webfetch"
	default:
		return ""
	}
}

// acpEffectivePolicy builds the permission policy evaluated before prompting
// the user for an ACP session/request_permission call. It starts from explicit
// Ask (never inheriting native read-allow defaults blindly) and layers on
// Bypass/AcceptEdits mode, operator rules, session rules, and saved project
// approvals.
func acpEffectivePolicy(db *gorm.DB, projectID string, sessionPermissions ...string) permission.Policy {
	set := permission.Ruleset{
		{Action: "*", Resource: "*", Effect: permission.Ask},
	}
	switch readPermissionMode() {
	case config.PermModeBypass:
		return permission.NewPolicy(permission.Ruleset{
			{Action: "*", Resource: "*", Effect: permission.Allow},
		}, nil)
	case config.PermModeAcceptEdits:
		set = append(set,
			permission.Rule{Action: "edit", Resource: "*", Effect: permission.Allow},
			permission.Rule{Action: "acp:edit", Resource: "*", Effect: permission.Allow},
		)
	}
	if operatorRules := agentConfig().Ruleset(); len(operatorRules) > 0 {
		set = append(set, operatorRules...)
	}
	for _, raw := range sessionPermissions {
		if parsed := parseSessionPermissionRules(raw); len(parsed) > 0 {
			set = append(set, parsed...)
		}
	}
	if db == nil || strings.TrimSpace(projectID) == "" {
		return permission.NewPolicy(set, nil)
	}
	var rows []model.PermissionSavedModel
	if err := db.Where("project_id = ?", projectID).Order("time_created asc").Find(&rows).Error; err != nil {
		return permission.NewPolicy(set, nil)
	}
	saved := make(permission.Ruleset, 0, len(rows))
	for _, row := range rows {
		saved = append(saved, permission.Rule{Action: row.Action, Resource: row.Resource, Effect: permission.Allow})
	}
	return permission.NewPolicy(set, saved)
}

// acpAlwaysSavePattern returns the saved resource pattern(s) persisted when
// the user picks "Allow Always" on an ACP permission prompt.
//
// Broad native tool categories (edit/execute/read/search/fetch/think/delete/move)
// keep category-wide "*" matching; generic/MCP tools (kind="tool"/"other"/etc.)
// are scoped to the specific tool prefix extracted from title so approving one
// MCP tool never silently auto-approves unrelated MCP tools in the same project.
func acpAlwaysSavePattern(kind, title string) []string {
	switch strings.ToLower(strings.TrimSpace(kind)) {
	case "edit", "delete", "move", "execute", "read", "search", "fetch", "think":
		return []string{"*"}
	}
	trimmed := strings.TrimSpace(title)
	if trimmed == "" || trimmed == "ACP tool" {
		return nil
	}
	// Pattern like "ssh_exec: ls -la" or "github: list_issues" -> "ssh_exec:*"
	if colon := strings.IndexByte(trimmed, ':'); colon > 0 {
		prefix := strings.TrimSpace(trimmed[:colon])
		if prefix != "" && !strings.ContainsAny(prefix, " \t\n") {
			return []string{prefix + ":*"}
		}
	}
	fields := strings.Fields(trimmed)
	if len(fields) == 0 {
		return nil
	}
	firstLower := strings.ToLower(fields[0])
	switch firstLower {
	case "run", "call", "use", "invoke", "execute", "tool":
		if len(fields) >= 2 {
			// Trailing " *" in permission.wildcard matches both the exact
			// prefix and any trailing arguments after whitespace.
			return []string{fields[0] + " " + fields[1] + " *"}
		}
	}
	return []string{fields[0] + " *"}
}

// askACPPermission bridges an ACP agent's session/request_permission into
// PineCode's native permission policy & dock (permission.asked / session.permission.reply).
func askACPPermission(
	ctx context.Context,
	sessionID string,
	turnIDFn func() string,
	policyFn func() permission.Policy,
	unattended bool,
	req llm.PermissionRequest,
) (llm.PermissionAnswer, error) {
	kind := strings.TrimSpace(req.Kind)
	if kind == "" {
		kind = "tool"
	}
	title := strings.TrimSpace(req.Title)
	if title == "" {
		title = "ACP tool"
	}
	body := strings.TrimSpace(req.Body)

	hasAlways := false
	var warnings []string
	for _, opt := range req.Options {
		if opt.ID == "allow_always" || opt.Kind == "allow_always" {
			hasAlways = true
		}
		if w := strings.TrimSpace(opt.Warning); w != "" {
			warnings = append(warnings, w)
		}
	}

	policy := permission.NewPolicy(permission.Ruleset{
		{Action: "*", Resource: "*", Effect: permission.Ask},
	}, nil)
	if policyFn != nil {
		policy = policyFn()
	}

	acpAction := "acp:" + kind
	effect := policy.Evaluate(acpAction, title)
	if effect == permission.Ask {
		if canonical := acpCanonicalPermissionAction(kind); canonical != "" {
			if canonicalEffect := policy.Evaluate(canonical, title); canonicalEffect != permission.Ask {
				effect = canonicalEffect
			}
		}
	}
	switch effect {
	case permission.Allow:
		if hasAlways {
			return llm.PermissionAnswer{OptionID: "allow_always"}, nil
		}
		return llm.PermissionAnswer{OptionID: "allow"}, nil
	case permission.Deny:
		return llm.PermissionAnswer{OptionID: "reject"}, nil
	case permission.Ask:
		// Fall through to prompt the user interactively.
	}

	var save []string
	if hasAlways {
		// Presence of Save tells SessionPermissionDock to render the "Allow Always" button
		// and persists an `acp:<kind>` approval on the project when the user chooses it.
		save = acpAlwaysSavePattern(kind, title)
	}

	meta := map[string]any{
		"acp":   true,
		"kind":  kind,
		"title": title,
	}
	if body != "" {
		meta["input"] = acpPermissionInputMap(body)
	}
	promptMessage := title
	if len(warnings) > 0 {
		warningText := strings.Join(warnings, "\n")
		meta["warning"] = warningText
		promptMessage = title + "\n\n⚠ " + warningText
	}

	var source *permission.Source
	if toolID := acpToolID(req.ToolCallID); toolID != "" {
		msgID := ""
		if turnIDFn != nil {
			msgID = turnIDFn()
		}
		source = &permission.Source{
			Type:      "tool",
			MessageID: msgID,
			ID:        toolID,
		}
	}

	decision := permissions.Ask(ctx, permission.Request{
		SessionID: sessionID,
		Action:    acpAction,
		Resources: []string{title},
		Save:      save,
		Message:   promptMessage,
		Metadata:  meta,
		Source:    source,
	}, policy, unattended)

	if ctx.Err() != nil {
		return llm.PermissionAnswer{Cancelled: true}, ctx.Err()
	}
	switch decision {
	case permission.Once:
		return llm.PermissionAnswer{OptionID: "allow"}, nil
	case permission.Always:
		if hasAlways {
			return llm.PermissionAnswer{OptionID: "allow_always"}, nil
		}
		return llm.PermissionAnswer{OptionID: "allow"}, nil
	default:
		return llm.PermissionAnswer{OptionID: "reject"}, nil
	}
}

func acpPermissionInputMap(body string) map[string]any {
	var parsed map[string]any
	if err := json.Unmarshal([]byte(body), &parsed); err == nil && len(parsed) > 0 {
		return parsed
	}
	return map[string]any{"details": body}
}

// providerACPInspect inspects an ACP agent draft or stored row to return its
// advertised session modes, authentication methods, and current defaults.
func (d Deps) providerACPInspect(ctx context.Context, in any) (any, error) {
	req, ok := in.(*contract.ProviderACPInspectRequest)
	if !ok {
		return nil, humaBadRequest("invalid ACP inspect request")
	}
	body := req.Body
	var stored *model.ProviderModel
	if body.ProviderID != nil {
		db, err := d.rdb()
		if err != nil {
			return nil, err
		}
		stored, err = provider.Get(db, string(*body.ProviderID))
		if errors.Is(err, provider.ErrNotFound) {
			return nil, humaNotFound("provider not found")
		}
		if err != nil {
			return nil, err
		}
	}
	res, err := provider.InspectACP(ctx, provider.Input{
		Name:      body.Name,
		Type:      body.Type,
		Proxy:     derefString(body.Proxy),
		TimeoutMS: body.TimeoutMS,
		ACP:       acpFromContract(body.ACP),
	}, stored)
	if err != nil {
		var acpErr *llm.ACPError
		if errors.As(err, &acpErr) {
			return nil, humaBadRequest(acpErr.Error())
		}
		return nil, humaBadRequest(err.Error())
	}

	out := &contract.ProviderACPInspectResponse{}
	out.Body.Modes = make([]contract.ProviderACPModeOption, 0, len(res.Modes))
	for _, m := range res.Modes {
		out.Body.Modes = append(out.Body.Modes, contract.ProviderACPModeOption{
			ID:          m.ID,
			Name:        m.Name,
			Description: m.Description,
		})
	}
	out.Body.ConfigOptions = acpConfigOptionsToContract(res.ConfigOptions)
	out.Body.AuthMethods = res.AuthMethods
	out.Body.CurrentModel = res.CurrentModel
	out.Body.CurrentMode = res.CurrentMode
	return out, nil
}

func acpConfigOptionsToContract(opts []llm.ACPConfigOptionInfo) []contract.ProviderACPConfigOption {
	out := make([]contract.ProviderACPConfigOption, 0, len(opts))
	for _, o := range opts {
		item := contract.ProviderACPConfigOption{
			ID:           o.ID,
			Name:         o.Name,
			Description:  o.Description,
			Category:     o.Category,
			Type:         o.Type,
			CurrentValue: o.CurrentValue,
			CurrentBool:  cloneBoolPtr(o.CurrentBool),
		}
		if len(o.Options) > 0 {
			item.Options = make([]contract.ProviderACPConfigOptionChoice, 0, len(o.Options))
			for _, ch := range o.Options {
				item.Options = append(item.Options, contract.ProviderACPConfigOptionChoice{
					Value:       ch.Value,
					Name:        ch.Name,
					Description: ch.Description,
				})
			}
		}
		out = append(out, item)
	}
	return out
}

// acpSessionBinding is persisted inside SessionModel.Metadata["acp"] so a
// PineCode restart can resume the ACP agent's native session via session/resume
// or session/load instead of replaying a truncated text transcript.
type acpSessionBinding struct {
	SessionID  string `json:"sessionId"`
	ProviderID string `json:"providerId"`
	CWD        string `json:"cwd"`
	LastDigest string `json:"lastDigest,omitempty"`
	External   bool   `json:"external,omitempty"`
}

func readSessionMetadataMap(db *gorm.DB, sessionID string) map[string]any {
	if db == nil || sessionID == "" {
		return map[string]any{}
	}
	var row model.SessionModel
	if err := db.Select("metadata").Where("id = ?", sessionID).First(&row).Error; err != nil {
		return map[string]any{}
	}
	return parseMetadataMap(row.Metadata)
}

func parseMetadataMap(raw string) map[string]any {
	out := map[string]any{}
	if strings.TrimSpace(raw) == "" {
		return out
	}
	_ = json.Unmarshal([]byte(raw), &out)
	if out == nil {
		return map[string]any{}
	}
	return out
}

func loadACPSessionBinding(db *gorm.DB, sessionID, providerID, cwd string) (acpSessionID, lastDigest string, external bool) {
	meta := readSessionMetadataMap(db, sessionID)
	raw, ok := meta["acp"]
	if !ok || raw == nil {
		return "", "", false
	}
	blob, err := json.Marshal(raw)
	if err != nil {
		return "", "", false
	}
	var b acpSessionBinding
	if err := json.Unmarshal(blob, &b); err != nil {
		return "", "", false
	}
	if b.SessionID == "" || b.ProviderID != providerID || (b.CWD != "" && cwd != "" && b.CWD != cwd) {
		return "", "", false
	}
	return b.SessionID, b.LastDigest, b.External
}

func saveACPSessionBinding(db *gorm.DB, sessionID, providerID, cwd, acpSessionID, lastDigest string) {
	if db == nil || sessionID == "" || acpSessionID == "" {
		return
	}
	var row model.SessionModel
	if err := db.Select("metadata", "leaf_id").Where("id = ?", sessionID).First(&row).Error; err != nil {
		return
	}
	meta := parseMetadataMap(row.Metadata)
	binding := acpSessionBinding{
		SessionID:  acpSessionID,
		ProviderID: providerID,
		CWD:        cwd,
		LastDigest: lastDigest,
	}
	meta["acp"] = binding
	delete(meta, "acpForkSource")
	if row.LeafID != nil {
		if leafID := strings.TrimSpace(*row.LeafID); leafID != "" {
			branches := parseACPBranchBindings(meta["acpBranches"])
			branches[leafID] = binding
			// Bound stored branch bindings to keep session metadata compact.
			if len(branches) > 16 {
				for k := range branches {
					if k != leafID {
						delete(branches, k)
						if len(branches) <= 16 {
							break
						}
					}
				}
			}
			meta["acpBranches"] = branches
		}
	}
	encoded, err := json.Marshal(meta)
	if err != nil {
		return
	}
	_ = db.Model(&model.SessionModel{}).Where("id = ?", sessionID).UpdateColumn("metadata", string(encoded)).Error
}

func parseACPBranchBindings(raw any) map[string]acpSessionBinding {
	out := map[string]acpSessionBinding{}
	if raw == nil {
		return out
	}
	blob, err := json.Marshal(raw)
	if err != nil {
		return out
	}
	_ = json.Unmarshal(blob, &out)
	if out == nil {
		return map[string]acpSessionBinding{}
	}
	return out
}

func loadACPForkSource(db *gorm.DB, sessionID, providerID, cwd string) (acpSessionID, afterDigest string) {
	meta := readSessionMetadataMap(db, sessionID)
	raw, ok := meta["acpForkSource"]
	if !ok || raw == nil {
		return "", ""
	}
	blob, err := json.Marshal(raw)
	if err != nil {
		return "", ""
	}
	var b acpSessionBinding
	if err := json.Unmarshal(blob, &b); err != nil {
		return "", ""
	}
	if b.SessionID == "" || b.ProviderID != providerID || (b.CWD != "" && cwd != "" && b.CWD != cwd) {
		return "", ""
	}
	return b.SessionID, b.LastDigest
}

// switchACPBranchBinding updates Metadata["acp"] when a session switches to a
// different tree leaf (via treeSelect or revertCommit) so ACP branches stay
// isolated and can natively resume or fork when supported.
func switchACPBranchBinding(db *gorm.DB, sessionID, targetLeafID string) {
	if db == nil || sessionID == "" {
		return
	}
	meta := readSessionMetadataMap(db, sessionID)
	branches := parseACPBranchBindings(meta["acpBranches"])
	if targetLeafID != "" {
		if b, ok := branches[targetLeafID]; ok && b.SessionID != "" {
			meta["acp"] = b
			delete(meta, "acpForkSource")
		} else {
			// Preserve the current binding only as an optional fork hint if
			// switching away from an active branch, and clear the direct resume
			// binding so the new branch cannot collide with post-rewind state.
			delete(meta, "acp")
			delete(meta, "acpForkSource")
		}
	} else {
		delete(meta, "acp")
		delete(meta, "acpForkSource")
	}
	encoded, err := json.Marshal(meta)
	if err != nil {
		return
	}
	_ = db.Model(&model.SessionModel{}).Where("id = ?", sessionID).UpdateColumn("metadata", string(encoded)).Error
}

// seedChildACPForkSource copies a parent session's active ACP binding into a
// newly created child session's `acpForkSource` metadata so the child can
// natively call `session/fork` when the agent advertises fork capability.
func seedChildACPForkSource(db *gorm.DB, parentID, childID, childDir string) {
	if db == nil || parentID == "" || childID == "" {
		return
	}
	parentMeta := readSessionMetadataMap(db, parentID)
	raw, ok := parentMeta["acp"]
	if !ok || raw == nil {
		return
	}
	blob, err := json.Marshal(raw)
	if err != nil {
		return
	}
	var b acpSessionBinding
	if err := json.Unmarshal(blob, &b); err != nil || b.SessionID == "" {
		return
	}
	if b.CWD != "" && childDir != "" && b.CWD != childDir {
		return
	}
	childMeta := readSessionMetadataMap(db, childID)
	childMeta["acpForkSource"] = b
	encoded, err := json.Marshal(childMeta)
	if err != nil {
		return
	}
	_ = db.Model(&model.SessionModel{}).Where("id = ?", childID).UpdateColumn("metadata", string(encoded)).Error
}

func loadSessionACPMode(db *gorm.DB, sessionID string) string {
	meta := readSessionMetadataMap(db, sessionID)
	if mode, ok := meta["acpMode"].(string); ok {
		return strings.TrimSpace(mode)
	}
	return ""
}

func saveSessionACPMode(db *gorm.DB, sessionID, modeID string) {
	if db == nil || sessionID == "" {
		return
	}
	modeID = strings.TrimSpace(modeID)
	meta := readSessionMetadataMap(db, sessionID)
	cur, _ := meta["acpMode"].(string)
	if cur == modeID {
		return
	}
	if modeID == "" {
		delete(meta, "acpMode")
	} else {
		meta["acpMode"] = modeID
	}
	encoded, err := json.Marshal(meta)
	if err != nil {
		return
	}
	if err := db.Model(&model.SessionModel{}).Where("id = ?", sessionID).UpdateColumn("metadata", string(encoded)).Error; err == nil {
		contract.PublishTypedEvent("session.metadata.updated", map[string]any{
			"sessionID": sessionID,
			"metadata":  meta,
		})
	}
}

func (d Deps) sessionSetACPMode(in any) (any, error) {
	req, ok := in.(*contract.SessionACPModeSetRequest)
	if !ok {
		return nil, humaBadRequest("invalid ACP mode request")
	}
	db, err := d.db()
	if err != nil {
		return nil, err
	}
	sessionID := string(req.SessionID)
	if _, err := d.sessionAt(db, sessionID); err != nil {
		return nil, err
	}
	modeID := strings.TrimSpace(req.Body.Mode)
	saveSessionACPMode(db, sessionID, modeID)
	out := &contract.SessionACPModeSetResponse{}
	out.Body.Mode = modeID
	return out, nil
}

func loadSessionACPConfig(db *gorm.DB, sessionID string) map[string]any {
	meta := readSessionMetadataMap(db, sessionID)
	raw, ok := meta["acpConfig"].(map[string]any)
	if !ok || len(raw) == 0 {
		return nil
	}
	out := make(map[string]any, len(raw))
	for k, v := range raw {
		out[k] = v
	}
	return out
}

func saveSessionACPConfig(db *gorm.DB, sessionID, configID string, value any) map[string]any {
	if db == nil || sessionID == "" || configID == "" {
		return map[string]any{}
	}
	meta := readSessionMetadataMap(db, sessionID)
	cfg, _ := meta["acpConfig"].(map[string]any)
	if cfg == nil {
		cfg = map[string]any{}
	}
	if value == nil {
		delete(cfg, configID)
	} else {
		cfg[configID] = value
	}
	if len(cfg) == 0 {
		delete(meta, "acpConfig")
	} else {
		meta["acpConfig"] = cfg
	}
	encoded, err := json.Marshal(meta)
	if err != nil {
		return cfg
	}
	if err := db.Model(&model.SessionModel{}).Where("id = ?", sessionID).UpdateColumn("metadata", string(encoded)).Error; err == nil {
		contract.PublishTypedEvent("session.metadata.updated", map[string]any{
			"sessionID": sessionID,
			"metadata":  meta,
		})
	}
	return cfg
}

func (d Deps) sessionSetACPConfig(ctx context.Context, in any) (any, error) {
	req, ok := in.(*contract.SessionACPConfigSetRequest)
	if !ok {
		return nil, humaBadRequest("invalid ACP config request")
	}
	configID := strings.TrimSpace(req.Body.ConfigID)
	if configID == "" {
		return nil, humaBadRequest("configID is required")
	}
	db, err := d.db()
	if err != nil {
		return nil, err
	}
	sessionID := string(req.SessionID)
	if _, err := d.sessionAt(db, sessionID); err != nil {
		return nil, err
	}
	var val any
	switch {
	case req.Body.BoolValue != nil:
		val = *req.Body.BoolValue
	case req.Body.Value != nil:
		if s := strings.TrimSpace(*req.Body.Value); s != "" {
			val = s
		}
	}
	cfg := saveSessionACPConfig(db, sessionID, configID, val)
	applied := false
	if val != nil {
		applied = llm.SetACPSessionConfigOption(ctx, sessionID, configID, val)
	}
	out := &contract.SessionACPConfigSetResponse{}
	out.Body.ConfigID = configID
	out.Body.Applied = applied
	out.Body.Config = cfg
	return out, nil
}

func (d Deps) providerACPDetect() (any, error) {
	found := llm.DetectLocalACPAgents()
	out := &contract.ProviderACPDetectResponse{}
	out.Body.Agents = make([]contract.ProviderACPDetectedAgent, 0, len(found))
	for _, a := range found {
		args := a.Args
		if args == nil {
			args = []string{}
		}
		out.Body.Agents = append(out.Body.Agents, contract.ProviderACPDetectedAgent{
			ID:            a.ID,
			Name:          a.Name,
			Command:       a.Command,
			ResolvedPath:  a.ResolvedPath,
			Args:          args,
			AuthMethod:    a.AuthMethod,
			PlanMode:      a.PlanMode,
			Description:   a.Description,
			SupportsSteer: a.SupportsSteer,
		})
	}
	return out, nil
}

func (d Deps) providerACPStatus(in any) (any, error) {
	req, ok := in.(*contract.ProviderACPStatusRequest)
	if !ok {
		return nil, humaBadRequest("invalid ACP status request")
	}
	rdb, err := d.rdb()
	if err != nil {
		return nil, err
	}
	rows, err := provider.List(rdb)
	if err != nil {
		return nil, err
	}
	dir := strings.TrimSpace(req.Directory)
	if dir == "" {
		dir = d.Directory
	}
	var mcpSpecs []mcp.ACPServerSpec
	if dir != "" && d.mcpPool() != nil {
		mcpSpecs = d.mcpPool().ACPServers(dir)
	}
	if d.MemoryMCP != nil && d.MemoryMCP.Active() {
		if u, hdrs, ok := d.MemoryMCP.Endpoint(""); ok {
			mcpSpecs = append(mcpSpecs, mcp.ACPServerSpec{
				Name:      memorytool.MCPServerName,
				Transport: "http",
				URL:       u,
				Headers:   hdrs,
			})
		}
	}
	tb := utils.Current().Agent.Toolbox
	if tb.SSHEnabled() && d.SSHMCP != nil && d.SSHMCP.Active() {
		if u, hdrs, ok := d.SSHMCP.Endpoint(); ok {
			mcpSpecs = append(mcpSpecs, mcp.ACPServerSpec{
				Name:      sshtool.MCPServerName,
				Transport: "http",
				URL:       u,
				Headers:   hdrs,
			})
		}
	}
	if tb.RedisEnabled() && d.RedisMCP != nil && d.RedisMCP.Active() {
		if u, hdrs, ok := d.RedisMCP.Endpoint(); ok {
			mcpSpecs = append(mcpSpecs, mcp.ACPServerSpec{
				Name:      redistool.MCPServerName,
				Transport: "http",
				URL:       u,
				Headers:   hdrs,
			})
		}
	}
	if tb.MQTTEnabled() && d.MQTTMCP != nil && d.MQTTMCP.Active() {
		if u, hdrs, ok := d.MQTTMCP.Endpoint(); ok {
			mcpSpecs = append(mcpSpecs, mcp.ACPServerSpec{
				Name:      mqtttool.MCPServerName,
				Transport: "http",
				URL:       u,
				Headers:   hdrs,
			})
		}
	}

	snapshots := llm.ACPRuntimeSnapshots()
	snapByName := map[string]llm.ACPRuntimeSnapshot{}
	for _, s := range snapshots {
		snapByName[s.ProviderName] = s
	}

	out := &contract.ProviderACPStatusResponse{}
	out.Body.Data = make([]contract.ProviderACPRuntimeStatus, 0)
	for _, row := range rows {
		if row.Type != "acp" || !row.Enabled {
			continue
		}
		item := contract.ProviderACPRuntimeStatus{
			ProviderID:    contract.ProviderID(row.ID),
			Name:          row.Name,
			DisplayName:   row.DisplayName,
			Modes:         []contract.ProviderACPModeOption{},
			ConfigOptions: []contract.ProviderACPConfigOption{},
			Commands:      []string{},
			MCPServers:    []string{},
		}
		if snap, ok := snapByName[row.Name]; ok {
			item.Running = snap.Running
			item.PID = snap.PID
			item.ActiveSessions = snap.ActiveSessions
			item.AgentName = snap.AgentName
			item.AgentVersion = snap.AgentVersion
			item.ProtocolVersion = snap.ProtocolVersion
			item.SupportsSteering = snap.SupportsSteering
			item.Tier = snap.Tier
			item.CurrentMode = snap.CurrentMode
			item.ConfigOptions = acpConfigOptionsToContract(snap.ConfigOptions)
			item.Capabilities = contract.ProviderACPCapabilities{
				Resume:          snap.Capabilities.Resume,
				Load:            snap.Capabilities.Load,
				Fork:            snap.Capabilities.Fork,
				Close:           snap.Capabilities.Close,
				List:            snap.Capabilities.List,
				Delete:          snap.Capabilities.Delete,
				StdioMCP:        snap.Capabilities.StdioMCP,
				HTTPMCP:         snap.Capabilities.HTTPMCP,
				SSEMCP:          snap.Capabilities.SSEMCP,
				ACPMCP:          snap.Capabilities.ACPMCP,
				AdditionalDirs:  snap.Capabilities.AdditionalDirs,
				EmbeddedContext: snap.Capabilities.EmbeddedContext,
				Image:           snap.Capabilities.Image,
				Audio:           snap.Capabilities.Audio,
				Compact:         snap.Capabilities.Compact,
			}
			for _, m := range snap.Modes {
				item.Modes = append(item.Modes, contract.ProviderACPModeOption{
					ID:          m.ID,
					Name:        m.Name,
					Description: m.Description,
				})
			}
			if len(snap.Commands) > 0 {
				item.Commands = append(item.Commands, snap.Commands...)
			}
			seenMCP := map[string]bool{}
			if snap.Capabilities.ACPMCP && len(mcpSpecs) > 0 {
				item.MCPServers = append(item.MCPServers, "pinecode (acp)")
				seenMCP["pinecode"] = true
			}
			for _, s := range mcpSpecs {
				if s.Name == "" || seenMCP[s.Name] {
					continue
				}
				switch s.Transport {
				case "stdio":
					if snap.Capabilities.StdioMCP {
						item.MCPServers = append(item.MCPServers, s.Name)
						seenMCP[s.Name] = true
					}
				case "http":
					if snap.Capabilities.HTTPMCP {
						item.MCPServers = append(item.MCPServers, s.Name)
						seenMCP[s.Name] = true
					}
				case "sse":
					if snap.Capabilities.SSEMCP {
						item.MCPServers = append(item.MCPServers, s.Name)
						seenMCP[s.Name] = true
					}
				}
			}
		} else {
			if modes, cur := llm.ACPModesFor(row.Name); len(modes) > 0 {
				item.CurrentMode = cur
				for _, m := range modes {
					item.Modes = append(item.Modes, contract.ProviderACPModeOption{
						ID:          m.ID,
						Name:        m.Name,
						Description: m.Description,
					})
				}
			}
			item.ConfigOptions = acpConfigOptionsToContract(llm.ACPConfigOptionsFor(row.Name))
			for _, cmd := range llm.ACPAvailableCommandsFor(row.Name) {
				item.Commands = append(item.Commands, cmd.Name)
				if cmd.Name == "compact" {
					item.Capabilities.Compact = true
				}
			}
		}
		out.Body.Data = append(out.Body.Data, item)
	}
	return out, nil
}

func (d Deps) providerACPRestart(in any) (any, error) {
	req, ok := in.(*contract.ProviderACPRestartRequest)
	if !ok {
		return nil, humaBadRequest("invalid ACP restart request")
	}
	rdb, err := d.rdb()
	if err != nil {
		return nil, err
	}
	row, err := provider.Get(rdb, string(req.ProviderID))
	if errors.Is(err, provider.ErrNotFound) {
		return nil, humaNotFound("provider not found")
	}
	if err != nil {
		return nil, err
	}
	if row.Type != "acp" {
		return nil, humaBadRequest("provider is not an ACP provider")
	}
	restarted := llm.RestartACPProvider(row.Name)
	out := &contract.ProviderACPRestartResponse{}
	out.Body.Restarted = restarted
	return out, nil
}

func acpAdditionalDirectories(db *gorm.DB, row *model.SessionModel, defaultDir string) []string {
	if row == nil {
		return nil
	}
	primary := filepath.Clean(strings.TrimSpace(row.Directory))
	seen := map[string]struct{}{}
	if primary != "" {
		seen[primary] = struct{}{}
	}
	var out []string
	add := func(dir string) {
		if len(out) >= 8 {
			return
		}
		dir = filepath.Clean(strings.TrimSpace(dir))
		if dir == "" || dir == "." {
			return
		}
		if _, dup := seen[dir]; dup {
			return
		}
		if info, err := os.Stat(dir); err != nil || !info.IsDir() {
			return
		}
		seen[dir] = struct{}{}
		out = append(out, dir)
	}
	// Include sibling worktrees belonging to the same project (when present).
	if db != nil && strings.TrimSpace(row.ProjectID) != "" {
		var proj model.ProjectModel
		if err := db.Select("worktree", "sandboxes").Where("id = ?", row.ProjectID).First(&proj).Error; err == nil {
			add(proj.Worktree)
			var sandboxes []string
			if strings.TrimSpace(proj.Sandboxes) != "" && json.Unmarshal([]byte(proj.Sandboxes), &sandboxes) == nil {
				for _, sb := range sandboxes {
					add(sb)
				}
			}
		}
	}
	if defaultDir != "" && defaultDir != primary {
		add(defaultDir)
	}
	return out
}

// applyACPSessionTitle stores an ACP agent's session_info_update title when the
// session has no user-authored title yet (empty or matching the first-prompt
// fallback title), then notifies connected clients via session.renamed.
func applyACPSessionTitle(db *gorm.DB, sessionID, rawTitle, fallbackTitle string) {
	if db == nil || sessionID == "" {
		return
	}
	line, _, _ := strings.Cut(strings.TrimSpace(rawTitle), "\n")
	runes := []rune(strings.TrimSpace(strings.Trim(line, "\"“”")))
	if len(runes) == 0 {
		return
	}
	if len(runes) > 80 {
		runes = runes[:80]
	}
	title := string(runes)

	var current model.SessionModel
	if err := db.Select("title").Where("id = ?", sessionID).First(&current).Error; err != nil {
		return
	}
	cur := strings.TrimSpace(current.Title)
	if cur != "" && (fallbackTitle == "" || cur != fallbackTitle) {
		return
	}
	if cur == title {
		return
	}
	q := db.Model(&model.SessionModel{}).
		Where("id = ? AND title = ?", sessionID, current.Title).
		Updates(map[string]any{
			"title":           title,
			"title_attempted": true,
			"time_updated":    time.Now().UnixMilli(),
		})
	if q.Error == nil && q.RowsAffected > 0 {
		notifyGlobalSearchTitleChanged(sessionID)
		contract.PublishTypedEvent("session.renamed", map[string]any{
			"sessionID": sessionID,
			"title":     title,
		})
	}
}

// recordACPContextUsage persists the live context usage reported by an ACP
// agent's usage_update into SessionModel.Metadata["acpUsage"], learns the
// reported context window onto the provider's model cache when size > 0, and
// notifies connected clients.
func recordACPContextUsage(db *gorm.DB, sessionID, providerID, modelID string, used, size int) {
	if db == nil || sessionID == "" || (used <= 0 && size <= 0) {
		return
	}
	meta := readSessionMetadataMap(db, sessionID)
	meta["acpUsage"] = map[string]any{
		"used": used,
		"size": size,
	}
	encoded, err := json.Marshal(meta)
	if err != nil {
		return
	}
	if err := db.Model(&model.SessionModel{}).Where("id = ?", sessionID).UpdateColumn("metadata", string(encoded)).Error; err == nil {
		contract.PublishTypedEvent("session.metadata.updated", map[string]any{
			"sessionID": sessionID,
			"metadata":  meta,
		})
	}
	if size > 0 && provider.LearnModelContextWindow(db, providerID, modelID, size) {
		contract.PublishTypedEvent("model.updated", map[string]any{})
	}
}

// clearACPContextUsage drops the live ACP context indicator metadata when the
// session moves to another model, so the composer does not keep showing the
// previous ACP agent's internal context usage after switching providers.
func clearACPContextUsage(db *gorm.DB, sessionID string) {
	if db == nil || sessionID == "" {
		return
	}
	meta := readSessionMetadataMap(db, sessionID)
	if _, ok := meta["acpUsage"]; !ok {
		return
	}
	delete(meta, "acpUsage")
	encoded, err := json.Marshal(meta)
	if err != nil {
		return
	}
	if err := db.Model(&model.SessionModel{}).Where("id = ?", sessionID).UpdateColumn("metadata", string(encoded)).Error; err == nil {
		contract.PublishTypedEvent("session.metadata.updated", map[string]any{
			"sessionID": sessionID,
			"metadata":  meta,
		})
	}
}

func acpMCPServers(pool *mcp.Pool, dir string) []llm.ACPMCPServer {
	if pool == nil || strings.TrimSpace(dir) == "" {
		return nil
	}
	specs := pool.ACPServers(dir)
	if len(specs) == 0 {
		return nil
	}
	out := make([]llm.ACPMCPServer, 0, len(specs))
	for _, s := range specs {
		out = append(out, llm.ACPMCPServer{
			Name:      s.Name,
			Transport: s.Transport,
			URL:       s.URL,
			Headers:   s.Headers,
			Command:   s.Command,
			Args:      s.Args,
			Env:       s.Env,
		})
	}
	return out
}

func acpMCPServersWithBuiltins(pool *mcp.Pool, dir string, memMCP *memorytool.MCPServer, sshMCP *sshtool.MCPServer, redisMCP *redistool.MCPServer, mqttMCP *mqtttool.MCPServer, projectID, sessionID string) []llm.ACPMCPServer {
	out := acpMCPServers(pool, dir)
	if memMCP != nil {
		if u, hdrs, ok := memMCP.Endpoint(projectID); ok {
			out = append(out, llm.ACPMCPServer{
				Name:      memorytool.MCPServerName,
				Transport: "http",
				URL:       u,
				Headers:   hdrs,
			})
		}
	}
	tb := utils.Current().Agent.Toolbox
	if tb.SSHEnabled() && sshMCP != nil && sshMCP.Active() {
		if u, hdrs, ok := sshMCP.Endpoint(sessionID); ok {
			out = append(out, llm.ACPMCPServer{
				Name:      sshtool.MCPServerName,
				Transport: "http",
				URL:       u,
				Headers:   hdrs,
			})
		}
	}
	if tb.RedisEnabled() && redisMCP != nil && redisMCP.Active() {
		if u, hdrs, ok := redisMCP.Endpoint(sessionID); ok {
			out = append(out, llm.ACPMCPServer{
				Name:      redistool.MCPServerName,
				Transport: "http",
				URL:       u,
				Headers:   hdrs,
			})
		}
	}
	if tb.MQTTEnabled() && mqttMCP != nil && mqttMCP.Active() {
		if u, hdrs, ok := mqttMCP.Endpoint(sessionID); ok {
			out = append(out, llm.ACPMCPServer{
				Name:      mqtttool.MCPServerName,
				Transport: "http",
				URL:       u,
				Headers:   hdrs,
			})
		}
	}
	return out
}

// evaluateToolboxToolPolicy applies host/connection aiPolicy rules for built-in
// SSH and Redis tools, returning a hard block reason (when denied/readonly) or
// adjusting action/save/meta for interactive permission approval.
func evaluateToolboxToolPolicy(
	ctx context.Context,
	sshMgr *sshbox.Manager,
	redisMgr *redisbox.Manager,
	toolName string,
	rawArgs json.RawMessage,
	action string,
	save []string,
	meta map[string]any,
) (string, []string, string) {
	if toolName == "ssh_exec" || toolName == "ssh_sftp_write" {
		var fields map[string]any
		if len(rawArgs) > 0 {
			_ = json.Unmarshal(rawArgs, &fields)
		}
		hostQuery := textField(fields, "host")
		if sshMgr != nil && hostQuery != "" {
			if host, resolveErr := sshMgr.ResolveHost(ctx, hostQuery); resolveErr == nil {
				meta["sshHost"] = host.Name
				meta["sshPolicy"] = string(host.EffectiveAIPolicy())
				switch host.EffectiveAIPolicy() {
				case sshbox.AIPolicyDeny:
					return action, save, fmt.Sprintf("AI access is denied on SSH host %q (aiPolicy=deny).", host.Name)
				case sshbox.AIPolicyReadOnly:
					if toolName == "ssh_sftp_write" {
						return action, save, fmt.Sprintf("SSH host %q is readonly for AI; refusing SFTP write.", host.Name)
					}
					if !sshtool.IsReadOnlyCommand(textField(fields, "command")) {
						return action, save, fmt.Sprintf("SSH host %q is readonly for AI; refusing non-readonly command.", host.Name)
					}
					action = "read"
				case sshbox.AIPolicyAskWrite:
					if toolName == "ssh_exec" {
						cmd := textField(fields, "command")
						analysis := shellpolicy.Analyze(cmd)
						if analysis.Dangerous {
							action = "ssh_dangerous"
							save = nil
							meta["dangerReason"] = analysis.DangerReason
						} else if sshtool.IsReadOnlyCommand(cmd) {
							action = "read"
						}
					}
				case sshbox.AIPolicyAllowAll:
					if toolName == "ssh_exec" {
						if analysis := shellpolicy.Analyze(textField(fields, "command")); analysis.Dangerous {
							action = "ssh_dangerous"
							save = nil
							meta["dangerReason"] = analysis.DangerReason
						} else {
							action = "read"
						}
					} else {
						action = "read"
					}
				}
			}
		}
	}
	if toolName == "redis_exec" {
		var fields map[string]any
		if len(rawArgs) > 0 {
			_ = json.Unmarshal(rawArgs, &fields)
		}
		connQuery := textField(fields, "connection")
		verb := textField(fields, "command")
		if redisMgr != nil && connQuery != "" {
			if conn, resolveErr := redisMgr.Resolve(ctx, connQuery); resolveErr == nil {
				meta["redisConnection"] = conn.Name
				meta["redisPolicy"] = string(conn.EffectiveAIPolicy())
				switch conn.EffectiveAIPolicy() {
				case redisbox.AIPolicyDeny:
					return action, save, fmt.Sprintf("AI access is denied on Redis connection %q (aiPolicy=deny).", conn.Name)
				case redisbox.AIPolicyReadOnly:
					if !redistool.IsReadOnlyCommand(verb) {
						return action, save, fmt.Sprintf("Redis connection %q is readonly for AI; refusing %s.", conn.Name, strings.ToUpper(verb))
					}
					action = "read"
				case redisbox.AIPolicyAskWrite:
					if dangerous, reason := redistool.IsDangerousCommand(verb); dangerous {
						action = "redis_dangerous"
						save = nil
						meta["dangerReason"] = reason
					} else if redistool.IsReadOnlyCommand(verb) {
						action = "read"
					}
				case redisbox.AIPolicyAllowAll:
					if dangerous, reason := redistool.IsDangerousCommand(verb); dangerous {
						action = "redis_dangerous"
						save = nil
						meta["dangerReason"] = reason
					} else {
						action = "read"
					}
				}
			}
		}
	}
	return action, save, ""
}

// authorizeBuiltinMCPTool bridges built-in loopback MCP calls (pinecode-ssh,
// pinecode-redis, pinecode-mqtt) from ACP agents into PineCode's native
// permission policy & interactive approval dock for sessionID.
func (d Deps) authorizeBuiltinMCPTool(ctx context.Context, sessionID, toolName string, rawArgs []byte) error {
	sessionID = strings.TrimSpace(sessionID)
	if sessionID == "" {
		return nil
	}
	var projectID, dir, sessionPerms string
	if db, err := d.db(); err == nil && db != nil {
		var row model.SessionModel
		if err := db.Select("project_id", "directory", "permissions").Where("id = ?", sessionID).First(&row).Error; err == nil {
			projectID = row.ProjectID
			dir = row.Directory
			sessionPerms = row.Permissions
		}
	}
	var db *gorm.DB
	if resolved, err := d.db(); err == nil {
		db = resolved
	}
	policy := permissionSet(db, projectID, sessionPerms)
	action, resources, save := permissionForTool(toolName, json.RawMessage(rawArgs), dir)
	meta := map[string]any{
		"mcp":   true,
		"tool":  toolName,
		"input": objectOf(json.RawMessage(rawArgs)),
	}
	var blockReason string
	action, save, blockReason = evaluateToolboxToolPolicy(ctx, d.SSH, d.Redis, toolName, json.RawMessage(rawArgs), action, save, meta)
	if blockReason != "" {
		return errors.New(blockReason)
	}
	decision := permissions.Ask(ctx, permission.Request{
		SessionID: sessionID,
		Action:    action,
		Resources: resources,
		Save:      save,
		Metadata:  meta,
	}, policy, unattendedTurn())
	if decision == permission.Reject {
		return errors.New("user declined this tool call; do not repeat it, ask what to do instead")
	}
	return nil
}

func acpMCPBridge(pool *mcp.Pool, dir string) llm.ACPMCPBridge {
	if pool == nil || strings.TrimSpace(dir) == "" {
		return nil
	}
	if len(pool.ACPServers(dir)) == 0 && len(pool.Tools(dir)) == 0 {
		return nil
	}
	return pool.NewACPBridge(dir)
}

func (d Deps) acpMCPBridgeForSession(dir, sessionID, projectID, sessionPerms string, turnIDFn func() string) llm.ACPMCPBridge {
	pool := d.mcpPool()
	if pool == nil || strings.TrimSpace(dir) == "" {
		return nil
	}
	if len(pool.ACPServers(dir)) == 0 && len(pool.Tools(dir)) == 0 {
		return nil
	}
	bridge := pool.NewACPBridge(dir)
	if strings.TrimSpace(sessionID) != "" {
		bridge.SetAuthorizer(func(ctx context.Context, server, tool string, rawArgs []byte) error {
			var db *gorm.DB
			if resolved, err := d.db(); err == nil {
				db = resolved
			}
			policy := permissionSet(db, projectID, sessionPerms)
			action := server + "_" + tool
			res := server + ":" + tool
			meta := map[string]any{
				"mcp":    true,
				"server": server,
				"tool":   tool,
				"input":  objectOf(json.RawMessage(rawArgs)),
			}
			var source *permission.Source
			if turnIDFn != nil {
				if msgID := turnIDFn(); msgID != "" {
					source = &permission.Source{
						Type:      "tool",
						MessageID: msgID,
						ID:        "mcp:" + res,
					}
				}
			}
			decision := permissions.Ask(ctx, permission.Request{
				SessionID: sessionID,
				Action:    action,
				Resources: []string{res},
				Save:      []string{"*"},
				Metadata:  meta,
				Source:    source,
			}, policy, unattendedTurn())
			if decision == permission.Reject {
				return errors.New("user declined this tool call; do not repeat it, ask what to do instead")
			}
			return nil
		})
	}
	return bridge
}

func publishACPSubagent(sessionID string, ev llm.ACPSubagentUpdate) {
	if sessionID == "" || strings.TrimSpace(ev.ChildSessionID) == "" {
		return
	}
	contract.PublishTypedEvent("session.acp.subagent", map[string]any{
		"sessionID":       sessionID,
		"childSessionID":  ev.ChildSessionID,
		"parentSessionID": ev.ParentSessionID,
		"toolCallID":      ev.ToolCallID,
		"title":           ev.Title,
		"prompt":          ev.Prompt,
		"model":           ev.Model,
		"status":          ev.Status,
		"result":          ev.Result,
	})
}

func publishACPState(sessionID string, ev llm.ACPStateUpdate) {
	if sessionID == "" || strings.TrimSpace(ev.State) == "" {
		return
	}
	contract.PublishTypedEvent("session.acp.state", map[string]any{
		"sessionID":  sessionID,
		"state":      ev.State,
		"stopReason": ev.StopReason,
	})
}

// findLinkedPinecodeSessions scans recent sessions for existing ACP session
// bindings belonging to providerID and returns a map of acpSessionID -> pinecodeSessionID.
func findLinkedPinecodeSessions(db *gorm.DB, providerID string) map[string]string {
	out := map[string]string{}
	if db == nil || strings.TrimSpace(providerID) == "" {
		return out
	}
	var rows []model.SessionModel
	if err := db.Select("id", "metadata").Where("metadata LIKE ?", "%\"acp\"%").Order("time_updated DESC").Limit(500).Find(&rows).Error; err != nil {
		return out
	}
	for _, r := range rows {
		meta := parseMetadataMap(r.Metadata)
		raw, ok := meta["acp"]
		if !ok || raw == nil {
			continue
		}
		blob, err := json.Marshal(raw)
		if err != nil {
			continue
		}
		var b acpSessionBinding
		if json.Unmarshal(blob, &b) != nil || b.SessionID == "" || b.ProviderID != providerID {
			continue
		}
		if _, exists := out[b.SessionID]; !exists {
			out[b.SessionID] = r.ID
		}
	}
	return out
}

func (d Deps) providerACPSessionsList(ctx context.Context, in any) (any, error) {
	req, ok := in.(*contract.ProviderACPSessionsListRequest)
	if !ok {
		return nil, humaBadRequest("invalid ACP sessions list request")
	}
	rdb, err := d.rdb()
	if err != nil {
		return nil, err
	}
	row, err := provider.Get(rdb, string(req.ProviderID))
	if errors.Is(err, provider.ErrNotFound) {
		return nil, humaNotFound("provider not found")
	}
	if err != nil {
		return nil, err
	}
	if row.Type != "acp" {
		return nil, humaBadRequest("provider is not an ACP provider")
	}
	dir := strings.TrimSpace(req.Directory)
	listCtx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	res, supportsDelete, err := llm.ListACPSessions(listCtx, providerInputFromRow(*row, "", agentconfig.ModelSettings{}), dir, strings.TrimSpace(req.Cursor))
	if err != nil {
		return nil, humaBadRequest("list ACP sessions failed: " + err.Error())
	}
	linked := findLinkedPinecodeSessions(rdb, row.ID)
	out := &contract.ProviderACPSessionsListResponse{}
	out.Body.Sessions = make([]contract.ProviderACPSessionItem, 0, len(res.Sessions))
	out.Body.NextCursor = res.NextCursor
	out.Body.SupportsDelete = supportsDelete
	for _, s := range res.Sessions {
		out.Body.Sessions = append(out.Body.Sessions, contract.ProviderACPSessionItem{
			ACPSessionID:      s.SessionID,
			CWD:               s.CWD,
			AdditionalDirs:    s.AdditionalDirectories,
			Title:             s.Title,
			UpdatedAt:         s.UpdatedAt,
			PinecodeSessionID: linked[s.SessionID],
		})
	}
	return out, nil
}

func (d Deps) providerACPSessionsAttach(in any) (any, error) {
	req, ok := in.(*contract.ProviderACPSessionsAttachRequest)
	if !ok {
		return nil, humaBadRequest("invalid ACP session attach request")
	}
	acpSessionID := strings.TrimSpace(req.Body.ACPSessionID)
	if acpSessionID == "" {
		return nil, humaBadRequest("acpSessionID is required")
	}
	db, err := d.db()
	if err != nil {
		return nil, err
	}
	row, err := provider.Get(db, string(req.ProviderID))
	if errors.Is(err, provider.ErrNotFound) {
		return nil, humaNotFound("provider not found")
	}
	if err != nil {
		return nil, err
	}
	if row.Type != "acp" {
		return nil, humaBadRequest("provider is not an ACP provider")
	}

	// Reuse existing linked PineCode session if already attached.
	linked := findLinkedPinecodeSessions(db, row.ID)
	if existingID := linked[acpSessionID]; existingID != "" {
		if existing, getErr := session.Get(db, existingID); getErr == nil && existing != nil {
			out := &contract.ProviderACPSessionsAttachResponse{}
			out.Body.Data = sessionDTO(*existing)
			out.Body.Created = false
			return out, nil
		}
	}

	directory := strings.TrimSpace(req.Body.Directory)
	if directory == "" {
		directory = d.Directory
	}
	if directory == "" {
		return nil, humaBadRequest("directory is required to attach an ACP session")
	}
	modelID := strings.TrimSpace(req.Body.ModelID)
	if modelID == "" {
		modelID = strings.TrimSpace(row.DefaultModel)
	}
	if modelID == "" {
		modelID = "default"
	}
	title := strings.TrimSpace(req.Body.Title)
	if title == "" {
		title = "ACP: " + acpShortID(acpSessionID)
	}

	metaMap := map[string]any{
		"acp": acpSessionBinding{
			SessionID:  acpSessionID,
			ProviderID: row.ID,
			CWD:        directory,
			External:   true,
		},
	}
	metaRaw, _ := json.Marshal(metaMap)
	modelRef := contract.ModelRef{
		ID:         modelID,
		ProviderID: contract.ProviderID(row.ID),
	}
	modelRaw, _ := json.Marshal(modelRef)

	d.Runs.workspace.Lock()
	defer d.Runs.workspace.Unlock()
	created, err := session.Create(db, session.CreateInput{
		Title:     title,
		Directory: directory,
		Model:     modelRaw,
		Metadata:  metaRaw,
	})
	if err != nil {
		return nil, err
	}
	contract.PublishTypedEvent("session.created", map[string]any{"sessionID": created.ID})

	out := &contract.ProviderACPSessionsAttachResponse{}
	out.Body.Data = sessionDTO(*created)
	out.Body.Created = true
	return out, nil
}

func (d Deps) providerACPSessionsDelete(ctx context.Context, in any) (any, error) {
	req, ok := in.(*contract.ProviderACPSessionsDeleteRequest)
	if !ok {
		return nil, humaBadRequest("invalid ACP session delete request")
	}
	acpSessionID := strings.TrimSpace(req.ACPSessionID)
	if acpSessionID == "" {
		return nil, humaBadRequest("acpSessionID is required")
	}
	rdb, err := d.rdb()
	if err != nil {
		return nil, err
	}
	row, err := provider.Get(rdb, string(req.ProviderID))
	if errors.Is(err, provider.ErrNotFound) {
		return nil, humaNotFound("provider not found")
	}
	if err != nil {
		return nil, err
	}
	if row.Type != "acp" {
		return nil, humaBadRequest("provider is not an ACP provider")
	}
	delCtx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	if err := llm.DeleteACPSession(delCtx, providerInputFromRow(*row, "", agentconfig.ModelSettings{}), acpSessionID); err != nil {
		return nil, humaBadRequest("delete ACP session failed: " + err.Error())
	}
	out := &contract.ProviderACPSessionsDeleteResponse{}
	out.Body.Deleted = true
	return out, nil
}

const acpCustomPromptAppendMaxBytes = 4 << 10

func acpSystemPromptAppend(ctx context.Context, db *gorm.DB, sessionID string, mem *memory.Manager, sshMgr *sshbox.Manager, redisMgr *redisbox.Manager, mqttMgr *mqttbox.Manager, projectID string) string {
	var sections []string
	if lang := strings.TrimSpace(preferredLanguage(ctx)); lang != "" {
		sections = append(sections, "Preferred user interface language: "+lang+".")
	}
	if db != nil {
		// Forward user-customized "agent" prompt override from Settings -> Prompts
		// (only when explicitly customized, never the built-in default template).
		if templates, err := readTemplates(db); err == nil {
			if custom, ok := templates.Overrides["agent"]; ok {
				custom = strings.TrimSpace(custom)
				if custom != "" {
					if len(custom) > acpCustomPromptAppendMaxBytes {
						custom = custom[:acpCustomPromptAppendMaxBytes]
					}
					sections = append(sections, "User custom system instructions:\n"+custom)
				}
			}
		}
		if sessionID != "" {
			if g, err := goal.Latest(db, sessionID); err == nil && g != nil && g.Status == "active" && strings.TrimSpace(g.Objective) != "" {
				sections = append(sections, "Active session goal: "+strings.TrimSpace(g.Objective))
			}
		}
	}
	if mem != nil && mem.Config().Enabled {
		if coreBlock := strings.TrimSpace(mem.RenderCorePrompt(ctx, projectID)); coreBlock != "" {
			sections = append(sections, coreBlock)
		}
		sections = append(sections, "PineCode long-term memory MCP server (`pinecode-memory`) is connected: use `memory_search` / `memory_read` / `memory_core` to recall user preferences or past decisions, and use `memory_note` / `memory_edit` when the user asks to remember something or establishes a durable preference/correction.")
	}
	tb := utils.Current().Agent.Toolbox
	if tb.SSHEnabled() {
		if sshBlock := strings.TrimSpace(sshtool.RenderHostDirectory(ctx, sshMgr)); sshBlock != "" {
			sections = append(sections, sshBlock)
			sections = append(sections, "PineCode managed SSH MCP server (`pinecode-ssh`) is connected: use `ssh_list_hosts`, `ssh_exec`, `ssh_sftp_list`, `ssh_sftp_read`, and `ssh_sftp_write` to operate on configured servers without ever asking the user for passwords or private keys.")
		}
	}
	if tb.RedisEnabled() {
		if redisBlock := strings.TrimSpace(redistool.RenderConnectionDirectory(ctx, redisMgr)); redisBlock != "" {
			sections = append(sections, redisBlock)
		}
		sections = append(sections, "PineCode managed Redis MCP server (`pinecode-redis`) is connected: use `redis_list_connections`, `redis_info`, `redis_scan_keys`, `redis_get`, and `redis_exec` to inspect and operate on configured Redis servers without ever asking the user for passwords.")
	}
	if tb.MQTTEnabled() {
		if mqttBlock := strings.TrimSpace(mqtttool.RenderConnectionDirectory(ctx, mqttMgr)); mqttBlock != "" {
			sections = append(sections, mqttBlock)
		}
		sections = append(sections, "PineCode managed MQTT MCP server (`pinecode-mqtt`) is connected: use `mqtt_list_connections`, `mqtt_status`, `mqtt_search_messages`, `mqtt_subscribe`, and `mqtt_publish` to inspect, subscribe, and publish over configured MQTT brokers without ever asking the user for passwords.")
	}
	return strings.Join(sections, "\n\n")
}

// publishACPNotice surfaces ACP v2 notice and compaction_update events on the
// live session timeline without polluting the LLM conversation transcript.
func publishACPNotice(sessionID string, notice llm.ACPNotice) {
	if sessionID == "" {
		return
	}
	title := strings.TrimSpace(notice.Title)
	desc := strings.TrimSpace(notice.Description)
	if title == "" && desc == "" {
		return
	}
	text := title
	if desc != "" {
		if text != "" {
			text += ": " + desc
		} else {
			text = desc
		}
	}
	contract.PublishTypedEvent("session.synthetic", map[string]any{
		"sessionID":   sessionID,
		"text":        text,
		"description": text,
		"metadata": map[string]any{
			"source":   "acp",
			"kind":     notice.Kind,
			"severity": notice.Severity,
		},
	})
}

var (
	// acpDetachedFlushDelay is how long a detached ACP turn waits after final
	// assistant text with no open tools before settling.
	acpDetachedFlushDelay = 3 * time.Second
	// acpDetachedMidTurnFlushDelay is used when only thinking or completed tool
	// updates have arrived (no final assistant text yet) so normal LLM inference
	// pauses between steps never split one turn into multiple "succeeded" flashes.
	acpDetachedMidTurnFlushDelay = 20 * time.Second
	// acpDetachedBusyFlushDelay is a safety cap while an ACP tool is still in
	// progress or the agent explicitly reported a busy state.
	acpDetachedBusyFlushDelay = 90 * time.Second
)

type acpDetachedCollector struct {
	mu     sync.Mutex
	active map[string]*acpDetachedTurn
}

type acpDetachedTurn struct {
	db        *gorm.DB
	sessionID string
	turn      *streamTurn
	text      strings.Builder
	reasoning strings.Builder
	timer     *time.Timer
	textOpen  bool
	thinkOpen bool
	agentBusy bool
}

func (dt *acpDetachedTurn) flushDelay() time.Duration {
	if dt.agentBusy || (dt.turn != nil && dt.turn.hasOpenAgentTools()) {
		return acpDetachedBusyFlushDelay
	}
	if dt.text.Len() == 0 {
		return acpDetachedMidTurnFlushDelay
	}
	return acpDetachedFlushDelay
}

func isACPBusyState(state string) bool {
	switch strings.ToLower(strings.TrimSpace(state)) {
	case "running", "busy", "working", "requires_action":
		return true
	default:
		return false
	}
}

var acpDetached = &acpDetachedCollector{
	active: map[string]*acpDetachedTurn{},
}

// handleACPDetachedEvent processes post-settle events emitted by an ACP agent
// after session/prompt returns (e.g. finished background commands or scheduled
// wakes), streaming them live and persisting them cleanly on settle.
func (d Deps) handleACPDetachedEvent(
	db *gorm.DB,
	sessionID, cwd, providerID, modelID string,
	agentID contract.AgentID,
	modelRef contract.ModelRef,
	fallbackTitle string,
	ev llm.ACPDetachedEvent,
) {
	if ev.Title != "" {
		applyACPSessionTitle(db, sessionID, ev.Title, fallbackTitle)
	}
	if ev.UsageUsed > 0 || ev.UsageSize > 0 {
		recordACPContextUsage(db, sessionID, providerID, modelID, ev.UsageUsed, ev.UsageSize)
	}
	if ev.ModeChanged != "" {
		saveSessionACPMode(db, sessionID, ev.ModeChanged)
	}
	if ev.Notice != nil {
		publishACPNotice(sessionID, *ev.Notice)
	}
	if ev.Subagent != nil {
		publishACPSubagent(sessionID, *ev.Subagent)
	}
	stateIdle := false
	if ev.StateChange != nil {
		publishACPState(sessionID, *ev.StateChange)
		state := strings.ToLower(strings.TrimSpace(ev.StateChange.State))
		stateIdle = state == "idle"
		if ev.Text == "" && ev.Reasoning == "" && ev.AgentTool == nil {
			if stateIdle {
				flushACPDetachedTurn(sessionID)
				return
			}
			acpDetached.mu.Lock()
			if dt := acpDetached.active[sessionID]; dt != nil {
				dt.agentBusy = isACPBusyState(state)
				if dt.timer != nil {
					dt.timer.Stop()
				}
				target := dt
				dt.timer = time.AfterFunc(dt.flushDelay(), func() {
					flushACPDetachedTurnWith(sessionID, target, false)
				})
			}
			acpDetached.mu.Unlock()
			return
		}
	}
	if ev.Text == "" && ev.Reasoning == "" && ev.AgentTool == nil {
		return
	}
	// Do not interfere if a regular turn is currently active on this session.
	if d.Runs != nil && d.Runs.active(sessionID) != nil {
		return
	}

	acpDetached.mu.Lock()
	dt := acpDetached.active[sessionID]
	if dt == nil {
		_, detachedConvIDs := extractParentAgyConvIDs(readSessionMetadataMap(db, sessionID))
		detachedACPSID := ""
		if len(detachedConvIDs) > 0 {
			detachedACPSID = detachedConvIDs[0]
		}
		dt = &acpDetachedTurn{
			db:        db,
			sessionID: sessionID,
			turn: &streamTurn{
				sessionID:    sessionID,
				cwd:          cwd,
				agent:        agentID,
				model:        modelRef,
				acpSessionID: detachedACPSID,
			},
		}
		acpDetached.active[sessionID] = dt
		contract.PublishTypedEvent("session.execution.started", map[string]any{"sessionID": sessionID})
		dt.turn.start()
	}
	if ev.StateChange != nil {
		dt.agentBusy = isACPBusyState(ev.StateChange.State)
	}
	if ev.Reasoning != "" {
		if !dt.thinkOpen {
			dt.thinkOpen = true
			dt.turn.stream(piagent.AssistantStreamEvent{Type: "thinking_start", ContentIndex: 0})
		}
		dt.reasoning.WriteString(ev.Reasoning)
		dt.turn.stream(piagent.AssistantStreamEvent{Type: "thinking_delta", ContentIndex: 0, Delta: ev.Reasoning})
	}
	if ev.Text != "" {
		if !dt.textOpen {
			dt.textOpen = true
			dt.turn.stream(piagent.AssistantStreamEvent{Type: "text_start", ContentIndex: 1})
		}
		dt.text.WriteString(ev.Text)
		dt.turn.stream(piagent.AssistantStreamEvent{Type: "text_delta", ContentIndex: 1, Delta: ev.Text})
	}
	if ev.AgentTool != nil {
		toolEv := piagent.AgentToolEvent{
			ID:        ev.AgentTool.ID,
			Name:      ev.AgentTool.Name,
			Title:     ev.AgentTool.Title,
			Kind:      ev.AgentTool.Kind,
			Status:    ev.AgentTool.Status,
			Input:     ev.AgentTool.Input,
			Output:    ev.AgentTool.Output,
			Locations: append([]string(nil), ev.AgentTool.Locations...),
		}
		for _, diff := range ev.AgentTool.Diffs {
			toolEv.Diffs = append(toolEv.Diffs, piagent.AgentToolDiff{
				Path:    diff.Path,
				OldText: diff.OldText,
				NewText: diff.NewText,
			})
		}
		dt.turn.stream(piagent.AssistantStreamEvent{Type: "agent_tool", AgentTool: &toolEv})
	}
	if dt.timer != nil {
		dt.timer.Stop()
	}
	if stateIdle {
		acpDetached.mu.Unlock()
		flushACPDetachedTurnWith(sessionID, dt, false)
		return
	}
	target := dt
	dt.timer = time.AfterFunc(dt.flushDelay(), func() {
		flushACPDetachedTurnWith(sessionID, target, false)
	})
	acpDetached.mu.Unlock()
}

func acpDetachedSnapshot(sessionID string) *contract.SessionMessageAssistant {
	acpDetached.mu.Lock()
	dt := acpDetached.active[sessionID]
	var turn *streamTurn
	if dt != nil {
		turn = dt.turn
	}
	acpDetached.mu.Unlock()
	if turn == nil {
		return nil
	}
	return turn.snapshot()
}

func flushACPDetachedTurn(sessionID string) {
	flushACPDetachedTurnWith(sessionID, nil, false)
}

func abortACPDetachedTurn(sessionID string) bool {
	return flushACPDetachedTurnWith(sessionID, nil, true)
}

func flushACPDetachedTurnWith(sessionID string, expected *acpDetachedTurn, aborted bool) bool {
	acpDetached.mu.Lock()
	dt := acpDetached.active[sessionID]
	if dt == nil || (expected != nil && dt != expected) {
		acpDetached.mu.Unlock()
		return false
	}
	delete(acpDetached.active, sessionID)
	if dt.timer != nil {
		dt.timer.Stop()
	}
	acpDetached.mu.Unlock()

	if dt.thinkOpen {
		dt.turn.stream(piagent.AssistantStreamEvent{Type: "thinking_end", ContentIndex: 0, Content: dt.reasoning.String()})
	}
	if dt.textOpen {
		dt.turn.stream(piagent.AssistantStreamEvent{Type: "text_end", ContentIndex: 1, Content: dt.text.String()})
	}
	dt.turn.closeOpenAgentTools(aborted)
	dt.turn.finishStream()

	var content piagent.ContentList
	if r := dt.reasoning.String(); r != "" {
		content = append(content, piagent.ThinkingContent{Thinking: r})
	}
	if txt := dt.text.String(); txt != "" {
		content = append(content, piagent.TextContent{Text: txt})
	}
	stopReason := piagent.StopStop
	outcome := "succeeded"
	eventType := "session.execution.succeeded"
	if aborted {
		stopReason = piagent.StopAborted
		outcome = "interrupted"
		eventType = "session.execution.interrupted"
	}
	msg := piagent.AssistantMessage{
		Content:    content,
		Model:      dt.turn.currentModel().ID,
		Provider:   string(dt.turn.currentModel().ProviderID),
		StopReason: stopReason,
		Timestamp:  time.Now().UnixMilli(),
	}
	if encoded, err := piagent.EncodeAgentMessage(msg); err == nil && dt.db != nil {
		now := time.Now().UnixMilli()
		payload := dt.turn.stamped(finishedPayload(encoded, aborted), 0)
		_ = session.Append(dt.db, sessionID, session.Entry{
			ID:      dt.turn.messageID(),
			Type:    "message",
			Data:    payload,
			Created: now,
		})
		dt.turn.markAppended()
		contract.PublishTypedEvent("message.updated", map[string]any{
			"sessionID": sessionID,
			"role":      "assistant",
		})
		idleID := newMessageID()
		_ = session.Append(dt.db, sessionID, session.Entry{
			ID:      idleID,
			Type:    "idle",
			Data:    idleMarkerData(outcome, ""),
			Created: now,
		})
		_ = dt.db.Model(&model.SessionModel{}).Where("id = ?", sessionID).Updates(map[string]any{
			"time_idle": now,
			"outcome":   outcome,
		}).Error
		contract.PublishEvent(map[string]any{
			"type":    eventType,
			"id":      "evt_" + strings.TrimPrefix(idleID, "msg_"),
			"created": now,
			"data":    map[string]any{"sessionID": sessionID},
		})
	}
	return true
}
