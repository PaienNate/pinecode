package contractimpl

import (
	"encoding/json"
	"fmt"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"

	"github.com/pmezard/go-difflib/difflib"

	piagent "github.com/PaienNate/pineagent"
)

// acpToolSource is the normalized input to the two-layer ACP tool adapter.
type acpToolSource struct {
	RawName   string
	Title     string
	Kind      string
	Fallback  string
	CWD       string
	Input     map[string]any
	Locations []string
	Diffs     []piagent.AgentToolDiff
	Output    string
}

// acpProjectedTool is the PineCode-native tool shape emitted to SSE and
// returned by transcript projection.
type acpProjectedTool struct {
	Name     string
	Input    map[string]any
	Metadata map[string]any
}

// acpProjectTool preserves the simpler helper signature used by existing tests.
func acpProjectTool(title, kind, fallbackName string, rawInput map[string]any) (string, map[string]any) {
	res := acpProjectToolEx(acpToolSource{
		Title:    title,
		Kind:     kind,
		Fallback: fallbackName,
		Input:    rawInput,
	})
	return res.Name, res.Input
}

// acpProjectToolEx maps an ACP agent tool call through two layers:
//  1. Agent-specific adapters (currently `agy`, extensible for Claude/Codex)
//  2. Generic ACP protocol mapping (`kind` + standard parameter names)
//  3. Clean fallback for arbitrary/MCP tools.
func acpProjectToolEx(src acpToolSource) acpProjectedTool {
	input := acpCloneRecoverInput(src.Input)
	src.Input = input

	if projected, ok := acpAdaptAgy(src); ok {
		return projected
	}
	if projected, ok := acpAdaptGeneric(src); ok {
		return projected
	}
	return acpAdaptFallback(src)
}

func acpCloneRecoverInput(raw map[string]any) map[string]any {
	out := make(map[string]any, len(raw)+4)
	for k, v := range raw {
		out[k] = v
	}
	// Legacy ACP tool calls saved before structured JSON trimming could have
	// rawInput cut mid-JSON at 4 KB, causing objectOf() to wrap the truncated
	// JSON string under {"value": "{\"Path\":\"..."}. Best-effort recover key
	// scalar fields so historic sessions align cleanly without DB migration.
	if rawVal, ok := out["value"].(string); ok {
		trimmed := strings.TrimSpace(rawVal)
		if strings.HasPrefix(trimmed, "{") {
			var parsed map[string]any
			if err := json.Unmarshal([]byte(trimmed), &parsed); err == nil {
				for k, v := range parsed {
					if _, exists := out[k]; !exists {
						out[k] = v
					}
				}
			} else {
				for k, v := range acpExtractTruncatedJSONStrings(trimmed) {
					if _, exists := out[k]; !exists {
						out[k] = v
					}
				}
			}
		}
	}
	return out
}

var acpTruncatedKeyPattern = regexp.MustCompile(`"(Path|filePath|file_path|path|CommandLine|command|cmd|toolSummary|description|Action|TaskId|Role|TypeName|Prompt|Query|query|Pattern|pattern|Url|url|Name|Target|Replacement|Content|Message|Recipient|CronExpression)"\s*:\s*"((?:\\.|[^"\\])*)"`)

func acpExtractTruncatedJSONStrings(raw string) map[string]string {
	matches := acpTruncatedKeyPattern.FindAllStringSubmatch(raw, -1)
	if len(matches) == 0 {
		return nil
	}
	out := make(map[string]string, len(matches))
	for _, m := range matches {
		if len(m) < 3 {
			continue
		}
		if _, exists := out[m[1]]; exists {
			continue
		}
		if unq, err := strconv.Unquote(`"` + m[2] + `"`); err == nil {
			out[m[1]] = unq
		} else {
			out[m[1]] = m[2]
		}
	}
	return out
}

// acpCanonicalActionName strips common ACP title prefixes ("Run ", "Call ", "Use ")
// and returns a lowercased bare tool name if the raw name or title identifies a single tool.
func acpCanonicalActionName(rawName, title, fallback string) string {
	for _, raw := range []string{rawName, title, fallback} {
		clean := acpSingleLine(raw, 0)
		for _, prefix := range []string{"Run ", "Call ", "Use ", "run ", "call ", "use "} {
			if strings.HasPrefix(clean, prefix) {
				clean = strings.TrimSpace(strings.TrimPrefix(clean, prefix))
				break
			}
		}
		if clean != "" && !strings.ContainsAny(clean, " \t\n\r/\\") && len([]rune(clean)) <= 48 {
			return strings.ToLower(clean)
		}
	}
	return ""
}

// acpIsUpdateSteps reports whether rawName, title, or fallback identifies the
// Antigravity update_steps checklist tool (including spaced titles such as
// "Update steps" or prefixed forms such as "Run update_steps").
func acpIsUpdateSteps(rawName, title, fallback string) bool {
	for _, raw := range []string{rawName, title, fallback} {
		clean := acpSingleLine(raw, 0)
		for _, prefix := range []string{"Run ", "Call ", "Use ", "run ", "call ", "use "} {
			if strings.HasPrefix(clean, prefix) {
				clean = strings.TrimSpace(strings.TrimPrefix(clean, prefix))
				break
			}
		}
		norm := strings.ToLower(clean)
		norm = strings.ReplaceAll(norm, "-", "_")
		norm = strings.ReplaceAll(norm, " ", "_")
		if norm == "update_steps" {
			return true
		}
	}
	return false
}

// acpAdaptAgy maps Antigravity (`agy`) built-in tools to native PineCode tools
// (or clean localized control-tool rows).
func acpAdaptAgy(src acpToolSource) (acpProjectedTool, bool) {
	action := acpCanonicalActionName(src.RawName, src.Title, src.Fallback)
	input := src.Input

	// 1. update_steps -> native todowrite (drives SessionTodoPill, hidden from timeline tool count)
	isUpdateSteps := action == "update_steps" || acpIsUpdateSteps(src.RawName, src.Title, src.Fallback)
	if isUpdateSteps || hasSliceKey(input, "steps") {
		todos := acpTodosFromSteps(input["steps"])
		if len(todos) == 0 {
			// Preserve already-projected todos when re-projecting an existing row
			// (e.g. completion frame without rawInput or reload from SQLite).
			todos = acpTodosFromSteps(input["todos"])
		}
		if len(todos) > 0 {
			return acpProjectedTool{
				Name:  "todowrite",
				Input: map[string]any{"todos": todos},
			}, true
		}
		if isUpdateSteps {
			return acpProjectedTool{
				Name:  "todowrite",
				Input: map[string]any{"todos": []map[string]any{}},
			}, true
		}
	}

	// 2. invoke_subagent -> native subagent
	if action == "invoke_subagent" || (firstNonEmptyString(input, "Role") != "" && firstNonEmptyString(input, "Prompt", "TypeName") != "") {
		agent := firstNonEmptyString(input, "Role", "TypeName", "agent")
		desc := acpSingleLine(firstNonEmptyString(input, "Prompt", "description"), 140)
		norm := cloneMap(input)
		if agent != "" {
			norm["agent"] = agent
		}
		if desc != "" {
			norm["description"] = desc
		}
		return acpProjectedTool{Name: "subagent", Input: norm}, true
	}

	// 3. ask_question -> native question
	if action == "ask_question" || hasSliceKey(input, "questions") {
		if normalized := acpNormalizeQuestions(input["questions"]); len(normalized) > 0 {
			norm := cloneMap(input)
			norm["questions"] = normalized
			return acpProjectedTool{Name: "question", Input: norm}, true
		}
	}

	// 4. search_web -> native websearch
	if action == "search_web" {
		norm := cloneMap(input)
		if q := firstNonEmptyString(input, "query", "Query"); q != "" {
			norm["query"] = q
		}
		return acpProjectedTool{Name: "websearch", Input: norm}, true
	}

	// 5. agy control / orchestration tools (Scheme A: lightweight localized rows)
	switch {
	case action == "manage_task" || (firstNonEmptyString(input, "Action") != "" && firstNonEmptyString(input, "TaskId") != ""):
		return acpProjectedTool{
			Name:  "acp_task",
			Input: acpControlInput(acpManageTaskSummary(input)),
		}, true

	case action == "schedule" || input["DurationSeconds"] != nil || firstNonEmptyString(input, "CronExpression") != "":
		return acpProjectedTool{
			Name:  "acp_schedule",
			Input: acpControlInput(acpScheduleSummary(input)),
		}, true

	case action == "send_message" || (firstNonEmptyString(input, "Recipient") != "" && firstNonEmptyString(input, "Message") != ""):
		msg := acpSingleLine(firstNonEmptyString(input, "Message"), 120)
		if msg == "" {
			msg = acpShortID(firstNonEmptyString(input, "Recipient"))
		}
		return acpProjectedTool{
			Name:  "acp_message",
			Input: acpControlInput(msg),
		}, true

	case action == "define_subagent" || action == "manage_subagents":
		sub := firstNonEmptyString(input, "Name", "Action", "Description")
		return acpProjectedTool{
			Name:  "acp_subagent_manage",
			Input: acpControlInput(acpSingleLine(sub, 120)),
		}, true

	case action == "run_workflow":
		sub := firstNonEmptyString(input, "Description", "ScriptPath")
		if sub != "" && strings.Contains(sub, "/") {
			sub = acpNormalizePath(sub, src.CWD)
		}
		return acpProjectedTool{
			Name:  "acp_workflow",
			Input: acpControlInput(acpSingleLine(sub, 120)),
		}, true

	case action == "swarm":
		parts := []string{}
		if act := firstNonEmptyString(input, "action"); act != "" {
			parts = append(parts, act)
		}
		if nm := firstNonEmptyString(input, "name", "title"); nm != "" {
			parts = append(parts, nm)
		}
		return acpProjectedTool{
			Name:  "acp_swarm",
			Input: acpControlInput(acpSingleLine(strings.Join(parts, " · "), 120)),
		}, true
	}

	// 6. agy file/shell signatures when kind wasn't explicitly set
	if strings.TrimSpace(src.Kind) == "" || strings.EqualFold(src.Kind, "other") {
		if firstNonEmptyString(input, "CommandLine") != "" {
			src.Kind = "execute"
			return acpAdaptGeneric(src)
		}
		if firstNonEmptyString(input, "Path") != "" {
			if firstNonEmptyString(input, "Target", "Replacement", "Content") != "" || hasSliceKey(input, "Edits") {
				src.Kind = "edit"
				return acpAdaptGeneric(src)
			}
			src.Kind = "read"
			return acpAdaptGeneric(src)
		}
	}

	return acpProjectedTool{}, false
}

// acpAdaptGeneric maps standard ACP tool kinds (read, edit, delete, move,
// search, execute, fetch, plan, switch_mode) into native PineCode tools.
func acpAdaptGeneric(src acpToolSource) (acpProjectedTool, bool) {
	input := cloneMap(src.Input)
	k := strings.ToLower(strings.TrimSpace(src.Kind))

	switch k {
	case "plan":
		if todos := acpTodosFromPlan(input["todos"]); len(todos) > 0 {
			return acpProjectedTool{
				Name:  "todowrite",
				Input: map[string]any{"todos": todos},
			}, true
		}

	case "execute":
		cmd := firstNonEmptyString(input, "command", "CommandLine", "cmd", "script")
		if cmd == "" {
			cmd = strings.TrimSpace(src.Title)
		}
		if cmd == "" {
			cmd = strings.TrimSpace(src.Fallback)
		}
		norm := map[string]any{}
		if cmd != "" {
			norm["command"] = cmd
		}
		if summary := firstNonEmptyString(input, "toolSummary", "description"); summary != "" {
			norm["description"] = acpSingleLine(summary, 160)
		}
		return acpProjectedTool{Name: "shell", Input: norm}, true

	case "read":
		path := acpResolvePath(src)
		if path != "" {
			norm := map[string]any{"path": path}
			if start, ok := firstPositiveInt(input, "offset", "StartLine", "start_line", "startLine"); ok {
				norm["offset"] = start
				if limit, ok := firstPositiveInt(input, "limit", "Limit"); ok {
					norm["limit"] = limit
				} else if end, ok := firstPositiveInt(input, "EndLine", "end_line", "endLine"); ok && end >= start {
					norm["limit"] = end - start + 1
				}
			} else if limit, ok := firstPositiveInt(input, "limit", "Limit"); ok {
				norm["limit"] = limit
			}
			return acpProjectedTool{Name: "read", Input: norm}, true
		}

	case "edit", "delete", "move":
		path := acpResolvePath(src)
		if path == "" && len(src.Diffs) > 0 {
			path = acpNormalizePath(src.Diffs[0].Path, src.CWD)
		}
		if path != "" {
			oldStr, newStr := acpEditDiffStrings(input)
			// When structured ACP diffs are present, prefer them for unified diff rendering.
			hasDiffOld := oldStr != ""
			for _, d := range src.Diffs {
				if d.OldText != "" {
					hasDiffOld = true
					break
				}
			}
			content := firstNonEmptyString(input, "content", "Content")
			if k == "edit" && content != "" && !hasDiffOld && newStr == "" {
				return acpProjectedTool{
					Name: "write",
					Input: map[string]any{
						"path":    path,
						"content": content,
					},
				}, true
			}
			diffOld, diffNew := oldStr, newStr
			if diffOld == "" && diffNew == "" && len(src.Diffs) > 0 {
				diffOld = src.Diffs[0].OldText
				diffNew = src.Diffs[0].NewText
			}
			meta := map[string]any{}
			files := acpBuildDiffFiles(path, src.Diffs, diffOld, diffNew, k, src.CWD)
			if len(files) > 0 {
				meta["files"] = files
			}
			norm := map[string]any{"path": path}
			// Keep small oldString/newString snippets from tool arguments, but do
			// not copy full-file src.Diffs blobs into input when metadata.files
			// already carries the compact unified diff.
			if len(files) == 0 || (len(oldStr)+len(newStr) <= maxRedundantDiffOutputBytes && (oldStr != "" || newStr != "")) {
				if oldStr != "" {
					norm["oldString"] = oldStr
				}
				if newStr != "" {
					norm["newString"] = newStr
				}
			}
			return acpProjectedTool{
				Name:     "edit",
				Input:    norm,
				Metadata: meta,
			}, true
		}

	case "search":
		if pattern := firstNonEmptyString(input, "pattern", "Pattern", "regex"); pattern != "" {
			norm := map[string]any{"pattern": pattern}
			if p := acpResolveSearchPath(input, src.CWD); p != "" {
				norm["path"] = p
			}
			if glob := firstNonEmptyString(input, "include", "glob"); glob != "" {
				norm["include"] = glob
			}
			// Distinguish glob (file matching) vs grep (content search)
			action := acpCanonicalActionName(src.RawName, src.Title, src.Fallback)
			if action == "glob" || action == "find_by_name" {
				return acpProjectedTool{Name: "glob", Input: norm}, true
			}
			return acpProjectedTool{Name: "grep", Input: norm}, true
		}
		if glob := firstNonEmptyString(input, "glob", "filePattern", "file_pattern"); glob != "" {
			norm := map[string]any{"pattern": glob}
			if p := acpResolveSearchPath(input, src.CWD); p != "" {
				norm["path"] = p
			}
			return acpProjectedTool{Name: "glob", Input: norm}, true
		}
		if query := firstNonEmptyString(input, "query", "Query"); query != "" {
			return acpProjectedTool{Name: "websearch", Input: map[string]any{"query": query}}, true
		}
		if p := acpResolveSearchPath(input, src.CWD); p != "" {
			return acpProjectedTool{Name: "list", Input: map[string]any{"path": p}}, true
		}

	case "fetch":
		if url := firstNonEmptyString(input, "url", "Url", "URL"); url != "" {
			return acpProjectedTool{Name: "webfetch", Input: map[string]any{"url": url}}, true
		}

	case "agent":
		norm := map[string]any{}
		if desc := firstNonEmptyString(input, "description", "title"); desc != "" {
			norm["description"] = acpSingleLine(desc, 160)
		} else if t := acpSingleLine(src.Title, 160); t != "" {
			norm["description"] = t
		}
		if prompt := firstNonEmptyString(input, "prompt", "task"); prompt != "" {
			norm["prompt"] = prompt
		}
		if model := firstNonEmptyString(input, "model"); model != "" {
			norm["model"] = model
		}
		if subType := firstNonEmptyString(input, "subagent_type", "agent_type", "role"); subType != "" {
			norm["subagent_type"] = subType
		}
		meta := map[string]any{}
		if cid := firstNonEmptyString(input, "childSessionId", "child_session_id"); cid != "" {
			meta["childSessionId"] = cid
		}
		return acpProjectedTool{
			Name:     "task",
			Input:    norm,
			Metadata: meta,
		}, true

	case "switch_mode":
		sub := firstNonEmptyString(input, "mode", "modeId", "target_mode")
		if sub == "" {
			sub = acpSingleLine(src.Title, 120)
		}
		return acpProjectedTool{
			Name:  "acp_mode",
			Input: acpControlInput(sub),
		}, true
	}

	return acpProjectedTool{}, false
}

// acpAdaptFallback produces a clean single-line generic card for arbitrary or
// third-party MCP tools that do not correspond to a native PineCode tool.
func acpAdaptFallback(src acpToolSource) acpProjectedTool {
	name := acpShortToolName(src.Title, src.Kind, src.Fallback)
	input := cloneMap(src.Input)
	cleanTitle := acpSingleLine(src.Title, 200)
	if cleanTitle != "" && !strings.EqualFold(cleanTitle, name) &&
		!strings.EqualFold(cleanTitle, "Run "+name) &&
		!strings.EqualFold(cleanTitle, "Call "+name) &&
		!strings.EqualFold(cleanTitle, "Use "+name) {
		if _, hasTitle := input["title"]; !hasTitle {
			input["title"] = cleanTitle
		}
	}
	return acpProjectedTool{Name: name, Input: input}
}

func acpControlInput(summary string) map[string]any {
	if summary == "" {
		return map[string]any{}
	}
	return map[string]any{"title": summary}
}

func acpManageTaskSummary(input map[string]any) string {
	act := strings.ToLower(strings.TrimSpace(firstNonEmptyString(input, "Action", "action")))
	label := act
	switch act {
	case "status":
		label = "查看状态"
	case "list":
		label = "列出任务"
	case "kill":
		label = "终止任务"
	case "send_input":
		label = "发送输入"
	}
	taskID := acpShortID(firstNonEmptyString(input, "TaskId", "taskId", "task_id"))
	if label != "" && taskID != "" {
		return label + " · " + taskID
	}
	if label != "" {
		return label
	}
	return taskID
}

func acpScheduleSummary(input map[string]any) string {
	var parts []string
	if cron := firstNonEmptyString(input, "CronExpression"); cron != "" {
		parts = append(parts, cron)
	} else if sec, ok := firstPositiveInt(input, "DurationSeconds"); ok {
		parts = append(parts, strconv.Itoa(sec)+"s")
	}
	if prompt := firstNonEmptyString(input, "Prompt"); prompt != "" {
		parts = append(parts, acpSingleLine(prompt, 100))
	}
	return strings.Join(parts, " · ")
}

func acpShortID(raw string) string {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return ""
	}
	if idx := strings.LastIndex(raw, "/"); idx >= 0 && idx+1 < len(raw) {
		return raw[idx+1:]
	}
	return raw
}

func acpMapSlice(raw any) []map[string]any {
	switch items := raw.(type) {
	case []map[string]any:
		return items
	case []any:
		if len(items) == 0 {
			return nil
		}
		out := make([]map[string]any, 0, len(items))
		for _, entry := range items {
			if m, ok := entry.(map[string]any); ok {
				out = append(out, m)
			}
		}
		return out
	default:
		return nil
	}
}

func acpTodosFromSteps(raw any) []map[string]any {
	items := acpMapSlice(raw)
	if len(items) == 0 {
		return nil
	}
	out := make([]map[string]any, 0, len(items))
	for _, m := range items {
		content := strings.TrimSpace(firstNonEmptyString(m, "title", "content", "label"))
		if content == "" {
			continue
		}
		status := acpNormalizeTodoStatus(firstNonEmptyString(m, "status"))
		out = append(out, map[string]any{
			"content": content,
			"status":  status,
		})
	}
	return out
}

func acpTodosFromPlan(raw any) []map[string]any {
	items := acpMapSlice(raw)
	if len(items) == 0 {
		return nil
	}
	out := make([]map[string]any, 0, len(items))
	for _, m := range items {
		content := strings.TrimSpace(firstNonEmptyString(m, "content", "title"))
		if content == "" {
			continue
		}
		out = append(out, map[string]any{
			"content": content,
			"status":  acpNormalizeTodoStatus(firstNonEmptyString(m, "status")),
		})
	}
	return out
}

func acpNormalizeTodoStatus(raw string) string {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "in_progress":
		return "in_progress"
	case "completed", "done":
		return "completed"
	case "cancelled", "canceled", "skipped", "failed":
		return "cancelled"
	default:
		return "pending"
	}
}

func acpNormalizeQuestions(raw any) []map[string]any {
	items := acpMapSlice(raw)
	if len(items) == 0 {
		return nil
	}
	out := make([]map[string]any, 0, len(items))
	for _, m := range items {
		q := strings.TrimSpace(firstNonEmptyString(m, "question", "Question"))
		if q == "" {
			continue
		}
		item := map[string]any{"question": q}
		if header := firstNonEmptyString(m, "header"); header != "" {
			item["header"] = header
		}
		var normOpts []map[string]any
		switch opts := m["options"].(type) {
		case []any:
			normOpts = make([]map[string]any, 0, len(opts))
			for _, o := range opts {
				switch ov := o.(type) {
				case string:
					if s := strings.TrimSpace(ov); s != "" {
						normOpts = append(normOpts, map[string]any{"label": s})
					}
				case map[string]any:
					if lbl := firstNonEmptyString(ov, "label", "title", "value"); lbl != "" {
						opt := map[string]any{"label": lbl}
						if desc := firstNonEmptyString(ov, "description"); desc != "" {
							opt["description"] = desc
						}
						normOpts = append(normOpts, opt)
					}
				}
			}
		case []map[string]any:
			normOpts = make([]map[string]any, 0, len(opts))
			for _, ov := range opts {
				if lbl := firstNonEmptyString(ov, "label", "title", "value"); lbl != "" {
					opt := map[string]any{"label": lbl}
					if desc := firstNonEmptyString(ov, "description"); desc != "" {
						opt["description"] = desc
					}
					normOpts = append(normOpts, opt)
				}
			}
		}
		if len(normOpts) > 0 {
			item["options"] = normOpts
		}
		if multi, ok := m["is_multi_select"].(bool); ok && multi {
			item["multiple"] = true
		} else if multi, ok := m["multiple"].(bool); ok && multi {
			item["multiple"] = true
		}
		out = append(out, item)
	}
	return out
}

func acpResolvePath(src acpToolSource) string {
	// Prefer explicit input path over relative title paths, falling back to
	// ACP locations and finally parsed title.
	p := firstNonEmptyString(src.Input, "path", "filePath", "file_path", "Path", "file")
	if p == "" && len(src.Locations) > 0 {
		p = strings.TrimSpace(src.Locations[0])
	}
	if p == "" {
		p = acpPathFromTitle(src.Title)
	}
	return acpNormalizePath(p, src.CWD)
}

func acpResolveSearchPath(input map[string]any, cwd string) string {
	p := firstNonEmptyString(input, "path", "Path", "directory", "Directory")
	if p == "" {
		return ""
	}
	return acpNormalizePath(p, cwd)
}

var acpRootPrefixes = []string{"home/", "opt/", "tmp/", "usr/", "var/", "etc/", "root/", "Users/", "mnt/", "srv/", "data/"}

// acpNormalizePath strips quirky leading "../../" prefixes that agy emits when
// turning absolute paths into relative-looking titles (e.g. "../../home/user/...")
// and converts paths inside cwd into clean workspace-relative paths.
func acpNormalizePath(raw, cwd string) string {
	p := strings.TrimSpace(raw)
	if p == "" {
		return ""
	}
	p = filepath.ToSlash(p)
	if strings.HasPrefix(p, "../") {
		trimmed := p
		for strings.HasPrefix(trimmed, "../") {
			trimmed = strings.TrimPrefix(trimmed, "../")
		}
		for _, root := range acpRootPrefixes {
			if strings.HasPrefix(trimmed, root) {
				p = "/" + trimmed
				break
			}
		}
	}
	p = filepath.ToSlash(filepath.Clean(p))
	if cwd != "" && filepath.IsAbs(p) {
		cleanCWD := filepath.Clean(cwd)
		if rel, err := filepath.Rel(cleanCWD, p); err == nil && rel != "" && rel != "." && !strings.HasPrefix(rel, "..") {
			return filepath.ToSlash(rel)
		}
	}
	return p
}

// acpBuildDiffFiles creates FileDiffInfo-compatible metadata entries so
// PineCode's native `edit` renderer displays syntax-highlighted unified diffs
// and +additions/-deletions badges.
func acpBuildDiffFiles(path string, diffs []piagent.AgentToolDiff, oldStr, newStr, kind, cwd string) []map[string]any {
	var items []piagent.AgentToolDiff
	if len(diffs) > 0 {
		items = diffs
	} else if oldStr != "" || newStr != "" {
		items = []piagent.AgentToolDiff{{Path: path, OldText: oldStr, NewText: newStr}}
	}
	if len(items) == 0 {
		return nil
	}
	out := make([]map[string]any, 0, len(items))
	for _, d := range items {
		filePath := acpNormalizePath(d.Path, cwd)
		if filePath == "" {
			filePath = path
		}
		if filePath == "" {
			continue
		}
		status := "modified"
		if kind == "delete" || (d.OldText != "" && d.NewText == "") {
			status = "deleted"
		} else if d.OldText == "" && d.NewText != "" {
			status = "added"
		}
		entry := acpUnifiedDiffEntry(filePath, d.OldText, d.NewText, status)
		if entry != nil {
			out = append(out, entry)
		}
	}
	return out
}

// maxACPDiffInputBytes bounds the combined old+new size fed into difflib on
// read/projection so a single giant generated file cannot stall CPU.
const maxACPDiffInputBytes = 512 * 1024

func acpUnifiedDiffEntry(file, oldText, newText, status string) map[string]any {
	if oldText == newText && status == "modified" {
		return nil
	}
	if len(oldText)+len(newText) > maxACPDiffInputBytes {
		return map[string]any{
			"file":      file,
			"patch":     fmt.Sprintf("--- a/%s\n+++ b/%s\n@@ -0,0 +0,0 @@\n (diff omitted: %d bytes)\n", file, file, len(oldText)+len(newText)),
			"additions": 0,
			"deletions": 0,
			"status":    status,
		}
	}
	aLines := acpDiffLines(oldText)
	bLines := acpDiffLines(newText)
	left, right := "a/"+file, "b/"+file
	switch status {
	case "added":
		left = "/dev/null"
	case "deleted":
		right = "/dev/null"
	}
	patch, err := difflib.GetUnifiedDiffString(difflib.UnifiedDiff{
		A:        aLines,
		B:        bLines,
		FromFile: left,
		ToFile:   right,
		Context:  3,
	})
	if err != nil || patch == "" {
		return nil
	}
	additions, deletions := countUnifiedDiffLines(patch)
	if additions == 0 && deletions == 0 && status == "modified" {
		return nil
	}
	return map[string]any{
		"file":      file,
		"patch":     patch,
		"additions": additions,
		"deletions": deletions,
		"status":    status,
	}
}

func countUnifiedDiffLines(patch string) (additions, deletions int) {
	inHunk := false
	for _, line := range strings.Split(patch, "\n") {
		if strings.HasPrefix(line, "@@") {
			inHunk = true
			continue
		}
		if !inHunk {
			continue
		}
		if strings.HasPrefix(line, "+") && !strings.HasPrefix(line, "+++") {
			additions++
		} else if strings.HasPrefix(line, "-") && !strings.HasPrefix(line, "---") {
			deletions++
		}
	}
	return additions, deletions
}

func acpDiffLines(text string) []string {
	if text == "" {
		return nil
	}
	lines := strings.SplitAfter(text, "\n")
	if lines[len(lines)-1] == "" {
		return lines[:len(lines)-1]
	}
	lines[len(lines)-1] += "\n\\ No newline at end of file\n"
	return lines
}

func hasSliceKey(m map[string]any, key string) bool {
	if m == nil {
		return false
	}
	switch s := m[key].(type) {
	case []any:
		return len(s) > 0
	case []map[string]any:
		return len(s) > 0
	default:
		return false
	}
}

func cloneMap(m map[string]any) map[string]any {
	out := make(map[string]any, len(m))
	for k, v := range m {
		out[k] = v
	}
	return out
}

func stringSliceOf(raw any) []string {
	items, ok := raw.([]any)
	if !ok || len(items) == 0 {
		return nil
	}
	out := make([]string, 0, len(items))
	for _, entry := range items {
		if s := strings.TrimSpace(stringOf(entry)); s != "" {
			out = append(out, s)
		}
	}
	return out
}

func agentToolDiffsOf(raw any) []piagent.AgentToolDiff {
	items, ok := raw.([]any)
	if !ok || len(items) == 0 {
		return nil
	}
	out := make([]piagent.AgentToolDiff, 0, len(items))
	for _, entry := range items {
		m, ok := entry.(map[string]any)
		if !ok {
			continue
		}
		path := strings.TrimSpace(firstNonEmptyString(m, "path", "Path"))
		oldText := stringOf(m["old_text"])
		if oldText == "" {
			oldText = stringOf(m["oldText"])
		}
		newText := stringOf(m["new_text"])
		if newText == "" {
			newText = stringOf(m["newText"])
		}
		if path == "" && oldText == "" && newText == "" {
			continue
		}
		out = append(out, piagent.AgentToolDiff{
			Path:    path,
			OldText: oldText,
			NewText: newText,
		})
	}
	return out
}
