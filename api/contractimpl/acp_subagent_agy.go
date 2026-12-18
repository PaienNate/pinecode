package contractimpl

import (
	"bufio"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"

	"gorm.io/gorm"

	"auth/api/contract"
	"auth/model"
	"auth/service/session"
)

const (
	acpSubagentKindAgy              = "agy"
	agyTranscriptMaxLineBytes       = 4 << 20
	agyTranscriptCacheMaxEntries    = 64
	agyRunningStaleWindow           = 15 * time.Minute
	agyParentMatchPrefixRuneLimit   = 120
	agyToolTimestampLayout          = "2006-01-02 15:04:05-07:00"
	agyToolTimestampLayoutSpace     = "2006-01-02 15:04:05 -07:00"
	agyTranscriptRelSuffix          = ".system_generated/logs/transcript.jsonl"
	agyDefaultSubagentTitleFallback = "Subagent"
)

var (
	// agyBrainRootOverride allows unit tests to point at a temp directory
	// instead of ~/.gemini/antigravity-cli/brain.
	agyBrainRootOverride string

	agyTranscriptCacheMu sync.RWMutex
	agyTranscriptCache   = map[string]*agyCachedProjection{}

	agyConvIDRe          = regexp.MustCompile(`"conversationId"\s*:\s*"([^"]+)"`)
	agyLogURIRe          = regexp.MustCompile(`"logAbsoluteUri"\s*:\s*"([^"]+)"`)
	agySystemSenderRe    = regexp.MustCompile(`sender=([^\s\]]+)`)
	agySafeConvIDPattern = regexp.MustCompile(`^[A-Za-z0-9._-]{4,128}$`)
)

// acpSubagentBinding is stored inside child session metadata under "acpSubagent".
type acpSubagentBinding struct {
	Kind                 string `json:"kind"`
	ConversationID       string `json:"conversationId"`
	LogPath              string `json:"logPath,omitempty"`
	ParentConversationID string `json:"parentConversationId,omitempty"`
	ProviderID           string `json:"providerId,omitempty"`
	ToolCallID           string `json:"toolCallId,omitempty"`
	Role                 string `json:"role,omitempty"`
	TypeName             string `json:"typeName,omitempty"`
	Prompt               string `json:"prompt,omitempty"`
}

// agySubagentInvocation captures one invoke_subagent call discovered from a
// parent agy conversation's transcript.jsonl.
type agySubagentInvocation struct {
	ConversationID       string
	LogPath              string
	ParentConversationID string
	Role                 string
	TypeName             string
	Prompt               string
	CreatedAtMs          int64
	ReportText           string
}

// agyTranscriptStep mirrors one JSONL line in agy's transcript.jsonl.
type agyTranscriptStep struct {
	StepIndex       int                     `json:"step_index"`
	Source          string                  `json:"source"`
	Type            string                  `json:"type"`
	Status          string                  `json:"status"`
	CreatedAt       string                  `json:"created_at"`
	Model           string                  `json:"model"`
	InputTokens     int64                   `json:"input_tokens"`
	OutputTokens    int64                   `json:"output_tokens"`
	CacheReadTokens int64                   `json:"cache_read_tokens"`
	Thinking        string                  `json:"thinking"`
	Content         string                  `json:"content"`
	Error           string                  `json:"error"`
	ExitCode        *int                    `json:"exit_code"`
	ToolCalls       []agyTranscriptToolCall `json:"tool_calls"`
}

type agyTranscriptToolCall struct {
	Name string         `json:"name"`
	Args map[string]any `json:"args"`
}

// agySubagentSummary aggregates live runtime stats for an agy child transcript.
type agySubagentSummary struct {
	Status       string // "running", "succeeded", "failed"
	CreatedMs    int64
	UpdatedMs    int64
	Model        string
	InputTokens  int64
	OutputTokens int64
	CacheRead    int64
	FinalSummary string
}

type agyCachedProjection struct {
	modTime  int64
	size     int64
	cwd      string
	provider string
	agent    string
	messages []contract.SessionMessageInfo
	summary  agySubagentSummary
}

func agyBrainRoot() string {
	if strings.TrimSpace(agyBrainRootOverride) != "" {
		return filepath.Clean(agyBrainRootOverride)
	}
	home, err := os.UserHomeDir()
	if err != nil || strings.TrimSpace(home) == "" {
		return ""
	}
	return filepath.Join(home, ".gemini", "antigravity-cli", "brain")
}

func isValidAgyConvID(id string) bool {
	return agySafeConvIDPattern.MatchString(strings.TrimSpace(id))
}

// resolveAgyTranscriptRelPath returns a safe relative path under agyBrainRoot
// for the given conversationID or optional file:// logPath.
func resolveAgyTranscriptRelPath(convID, logPath string) (rootDir, relPath string, ok bool) {
	rootDir = agyBrainRoot()
	if rootDir == "" {
		return "", "", false
	}
	cleanRoot := filepath.Clean(rootDir)

	if lp := strings.TrimSpace(logPath); lp != "" {
		candidate := lp
		if strings.HasPrefix(strings.ToLower(candidate), "file://") {
			if u, err := url.Parse(candidate); err == nil {
				if parsedPath, pathErr := localFileURIPath(u); pathErr == nil && parsedPath != "" {
					candidate = parsedPath
				}
			}
		}
		candidate = filepath.Clean(candidate)
		if rel, err := filepath.Rel(cleanRoot, candidate); err == nil &&
			rel != "" &&
			rel != "." &&
			!strings.HasPrefix(rel, "..") &&
			!filepath.IsAbs(rel) &&
			strings.HasSuffix(filepath.ToSlash(rel), "/transcript.jsonl") {
			return cleanRoot, rel, true
		}
	}

	cid := strings.TrimSpace(convID)
	if !isValidAgyConvID(cid) {
		return "", "", false
	}
	return cleanRoot, filepath.Join(cid, filepath.FromSlash(agyTranscriptRelSuffix)), true
}

func agyTranscriptAbsPath(convID, logPath string) string {
	rootDir, relPath, ok := resolveAgyTranscriptRelPath(convID, logPath)
	if !ok {
		return ""
	}
	return filepath.Join(rootDir, relPath)
}

func readAgyTranscriptSteps(convID, logPath string) ([]agyTranscriptStep, os.FileInfo, error) {
	rootDir, relPath, ok := resolveAgyTranscriptRelPath(convID, logPath)
	if !ok {
		return nil, nil, os.ErrNotExist
	}
	root, err := os.OpenRoot(rootDir)
	if err != nil {
		return nil, nil, err
	}
	defer func() { _ = root.Close() }()

	f, err := root.Open(relPath)
	if err != nil {
		return nil, nil, err
	}
	defer func() { _ = f.Close() }()

	stat, err := f.Stat()
	if err != nil {
		return nil, nil, err
	}

	steps := make([]agyTranscriptStep, 0, 32)
	reader := bufio.NewReaderSize(f, 64*1024)
	for {
		line, readErr := reader.ReadBytes('\n')
		if len(line) > 0 {
			trimmed := strings.TrimSpace(string(line))
			if trimmed != "" && len(trimmed) <= agyTranscriptMaxLineBytes {
				var step agyTranscriptStep
				if json.Unmarshal([]byte(trimmed), &step) == nil {
					steps = append(steps, step)
				}
			}
		}
		if errors.Is(readErr, io.EOF) {
			break
		}
		if readErr != nil {
			return steps, stat, readErr
		}
	}
	return steps, stat, nil
}

// extractAgySubagentRefFromOutput parses agy's standard invoke_subagent output
// text ("Created the following subagent: { conversationId, logAbsoluteUri }").
func extractAgySubagentRefFromOutput(text string) (convID, logPath string) {
	if strings.TrimSpace(text) == "" {
		return "", ""
	}
	if m := agyConvIDRe.FindStringSubmatch(text); len(m) >= 2 {
		if cid := strings.TrimSpace(m[1]); isValidAgyConvID(cid) {
			convID = cid
		}
	}
	if m := agyLogURIRe.FindStringSubmatch(text); len(m) >= 2 {
		logPath = strings.TrimSpace(m[1])
	}
	return convID, logPath
}

// decodeAgyTranscriptArgs unwraps agy transcript tool_calls args where scalar
// and JSON values are serialized as JSON-encoded strings (e.g. "\"foo\"", "5000").
func decodeAgyTranscriptArgs(raw map[string]any) map[string]any {
	if len(raw) == 0 {
		return map[string]any{}
	}
	out := make(map[string]any, len(raw))
	for k, v := range raw {
		s, ok := v.(string)
		if !ok {
			out[k] = v
			continue
		}
		trimmed := strings.TrimSpace(s)
		if trimmed == "" {
			out[k] = s
			continue
		}
		var decoded any
		if err := json.Unmarshal([]byte(trimmed), &decoded); err == nil {
			out[k] = decoded
		} else {
			out[k] = s
		}
	}
	return out
}

func parseAgySubagentBinding(meta map[string]any) (*acpSubagentBinding, bool) {
	if len(meta) == 0 {
		return nil, false
	}
	raw, ok := meta["acpSubagent"]
	if !ok || raw == nil {
		return nil, false
	}
	blob, err := json.Marshal(raw)
	if err != nil {
		return nil, false
	}
	var b acpSubagentBinding
	if err := json.Unmarshal(blob, &b); err != nil {
		return nil, false
	}
	if strings.TrimSpace(b.Kind) == "" || strings.TrimSpace(b.ConversationID) == "" {
		return nil, false
	}
	return &b, true
}

// extractParentAgyConvIDs collects all unique agy conversation IDs associated
// with a PineCode session (current binding + branch history).
func extractParentAgyConvIDs(meta map[string]any) (providerID string, convIDs []string) {
	if len(meta) == 0 {
		return "", nil
	}
	seen := map[string]bool{}
	add := func(cid, pid string) {
		cid = strings.TrimSpace(cid)
		if providerID == "" && strings.TrimSpace(pid) != "" {
			providerID = strings.TrimSpace(pid)
		}
		if cid == "" || !isValidAgyConvID(cid) || seen[cid] {
			return
		}
		seen[cid] = true
		convIDs = append(convIDs, cid)
	}

	if raw, ok := meta["acp"]; ok && raw != nil {
		if m, ok := raw.(map[string]any); ok {
			add(stringOf(m["sessionId"]), stringOf(m["providerId"]))
		}
	}
	if raw, ok := meta["acpBranches"]; ok && raw != nil {
		if branches, ok := raw.(map[string]any); ok {
			keys := make([]string, 0, len(branches))
			for k := range branches {
				keys = append(keys, k)
			}
			sort.Strings(keys)
			for _, k := range keys {
				if m, ok := branches[k].(map[string]any); ok {
					add(stringOf(m["sessionId"]), stringOf(m["providerId"]))
				}
			}
		}
	}
	return providerID, convIDs
}

// resolveAgySubagentsFromParent scans parent agy transcripts and extracts every
// invoke_subagent invocation paired with its child conversationId and any
// subsequent report sent back by the child to the parent.
func resolveAgySubagentsFromParent(parentConvIDs []string) []agySubagentInvocation {
	if len(parentConvIDs) == 0 {
		return nil
	}
	var all []agySubagentInvocation
	seenConv := map[string]int{}

	for _, parentID := range parentConvIDs {
		steps, _, err := readAgyTranscriptSteps(parentID, "")
		if err != nil || len(steps) == 0 {
			continue
		}
		reportsBySender := map[string]string{}
		for _, step := range steps {
			if step.Type == "SYSTEM_MESSAGE" {
				prompt, sender := extractAgySystemMessagePrompt(step.Content)
				if sender != "" && prompt != "" {
					reportsBySender[sender] = prompt
				}
			}
		}

		for i := range steps {
			step := steps[i]
			if step.Type != "PLANNER_RESPONSE" || len(step.ToolCalls) == 0 {
				continue
			}
			createdMs := parseAgyTimestampMs(step.CreatedAt)
			for j, tc := range step.ToolCalls {
				if !strings.EqualFold(strings.TrimSpace(tc.Name), "invoke_subagent") {
					continue
				}
				decoded := decodeAgyTranscriptArgs(tc.Args)
				role := strings.TrimSpace(firstNonEmptyString(decoded, "Role", "TypeName", "agent"))
				typeName := strings.TrimSpace(firstNonEmptyString(decoded, "TypeName"))
				prompt := strings.TrimSpace(firstNonEmptyString(decoded, "Prompt", "prompt"))

				// Pair with the corresponding GENERIC step at i + 1 + j.
				var childConvID, logPath string
				if resIdx := i + 1 + j; resIdx < len(steps) && steps[resIdx].Type == "GENERIC" {
					childConvID, logPath = extractAgySubagentRefFromOutput(steps[resIdx].Content)
				}
				if childConvID == "" {
					// Fallback: scan nearby GENERIC steps if tool results arrived out of order.
					limit := min(len(steps), i+1+len(step.ToolCalls)+2)
					for k := i + 1; k < limit; k++ {
						if steps[k].Type != "GENERIC" {
							continue
						}
						cid, lp := extractAgySubagentRefFromOutput(steps[k].Content)
						if cid != "" {
							if _, exists := seenConv[cid]; !exists {
								childConvID, logPath = cid, lp
								break
							}
						}
					}
				}
				if childConvID == "" {
					continue
				}
				inv := agySubagentInvocation{
					ConversationID:       childConvID,
					LogPath:              agyTranscriptAbsPath(childConvID, logPath),
					ParentConversationID: parentID,
					Role:                 role,
					TypeName:             typeName,
					Prompt:               prompt,
					CreatedAtMs:          createdMs,
					ReportText:           reportsBySender[childConvID],
				}
				if idx, exists := seenConv[childConvID]; exists {
					if all[idx].ReportText == "" && inv.ReportText != "" {
						all[idx].ReportText = inv.ReportText
					}
					continue
				}
				seenConv[childConvID] = len(all)
				all = append(all, inv)
			}
		}
	}
	return all
}

func matchAgySubagentInvocation(
	role, typeName, prompt, desc string,
	invocations []agySubagentInvocation,
	used map[int]bool,
) (agySubagentInvocation, bool) {
	norm := func(s string) string {
		return strings.TrimSpace(strings.ReplaceAll(s, "\r\n", "\n"))
	}
	prefix := func(s string) string {
		s = norm(s)
		runes := []rune(s)
		if len(runes) > agyParentMatchPrefixRuneLimit {
			return string(runes[:agyParentMatchPrefixRuneLimit])
		}
		return s
	}

	wantRole := strings.ToLower(strings.TrimSpace(role))
	wantType := strings.ToLower(strings.TrimSpace(typeName))
	wantPrompt := norm(prompt)
	wantPromptPrefix := prefix(prompt)
	wantDesc := acpSingleLine(desc, 100)

	// Pass 1: exact role + prompt prefix match.
	if wantPromptPrefix != "" {
		for i, inv := range invocations {
			if used[i] {
				continue
			}
			invRole := strings.ToLower(strings.TrimSpace(inv.Role))
			invPrefix := prefix(inv.Prompt)
			if invPrefix == "" {
				continue
			}
			if (wantRole == "" || invRole == "" || wantRole == invRole) &&
				(invPrefix == wantPromptPrefix || strings.HasPrefix(norm(inv.Prompt), wantPromptPrefix) || strings.HasPrefix(wantPrompt, invPrefix)) {
				used[i] = true
				return inv, true
			}
		}
	}

	// Pass 2: exact role + typeName match in order.
	if wantRole != "" {
		for i, inv := range invocations {
			if used[i] {
				continue
			}
			if strings.EqualFold(strings.TrimSpace(inv.Role), wantRole) &&
				(wantType == "" || inv.TypeName == "" || strings.EqualFold(strings.TrimSpace(inv.TypeName), wantType)) {
				used[i] = true
				return inv, true
			}
		}
	}

	// Pass 3: single-line description prefix match.
	if wantDesc != "" {
		for i, inv := range invocations {
			if used[i] {
				continue
			}
			invDesc := acpSingleLine(inv.Prompt, 100)
			if invDesc != "" && (strings.HasPrefix(invDesc, wantDesc) || strings.HasPrefix(wantDesc, invDesc)) {
				used[i] = true
				return inv, true
			}
		}
	}

	return agySubagentInvocation{}, false
}

func parseAgyTimestampMs(raw string) int64 {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return 0
	}
	for _, layout := range []string{time.RFC3339Nano, time.RFC3339, agyToolTimestampLayout, agyToolTimestampLayoutSpace} {
		if ts, err := time.Parse(layout, raw); err == nil {
			return ts.UnixMilli()
		}
	}
	return 0
}

func stripAgyToolHeader(content string) (body string, createdMs, completedMs int64) {
	lines := strings.Split(content, "\n")
	i := 0
	for i < len(lines) && i < 4 {
		line := strings.TrimSpace(lines[i])
		if after, ok := strings.CutPrefix(line, "Created At:"); ok {
			createdMs = parseAgyTimestampMs(after)
			i++
			continue
		}
		if after, ok := strings.CutPrefix(line, "Completed At:"); ok {
			completedMs = parseAgyTimestampMs(after)
			i++
			continue
		}
		break
	}
	return strings.TrimSpace(strings.Join(lines[i:], "\n")), createdMs, completedMs
}

func cleanAgyUserInput(content string) string {
	s := strings.TrimSpace(content)
	if idx := strings.Index(s, "<system-reminder>"); idx >= 0 {
		s = strings.TrimSpace(s[:idx])
	}
	s = strings.TrimPrefix(s, "<USER_REQUEST>")
	s = strings.TrimSuffix(s, "</USER_REQUEST>")
	return strings.TrimSpace(s)
}

func extractAgySystemMessagePrompt(content string) (prompt, sender string) {
	s := strings.TrimSpace(content)
	if m := agySystemSenderRe.FindStringSubmatch(s); len(m) >= 2 {
		sender = strings.TrimSpace(m[1])
	}
	if start := strings.Index(s, "<SYSTEM_MESSAGE>"); start >= 0 {
		s = s[start+len("<SYSTEM_MESSAGE>"):]
		if end := strings.LastIndex(s, "</SYSTEM_MESSAGE>"); end >= 0 {
			s = s[:end]
		}
	}
	s = strings.TrimSpace(s)
	if idx := strings.Index(s, "content="); idx >= 0 {
		s = strings.TrimSpace(s[idx+len("content="):])
	}
	return s, sender
}

func agyShortConvTag(convID string) string {
	clean := strings.ReplaceAll(strings.TrimSpace(convID), "-", "")
	if len(clean) > 12 {
		return clean[:12]
	}
	return clean
}

// projectAgySubagentTranscript reads an agy child conversation's
// transcript.jsonl and projects it directly into PineCode SessionMessageInfo
// messages plus a live runtime summary.
func projectAgySubagentTranscript(
	convID, logPath, cwd, providerID, agentName string,
) ([]contract.SessionMessageInfo, agySubagentSummary, error) {
	absPath := agyTranscriptAbsPath(convID, logPath)
	if absPath == "" {
		return nil, agySubagentSummary{}, os.ErrNotExist
	}

	steps, stat, err := readAgyTranscriptSteps(convID, logPath)
	if err != nil {
		return nil, agySubagentSummary{}, err
	}

	modNano := stat.ModTime().UnixNano()
	size := stat.Size()
	cacheKey := absPath

	agyTranscriptCacheMu.RLock()
	if cached, ok := agyTranscriptCache[cacheKey]; ok &&
		cached.modTime == modNano &&
		cached.size == size &&
		cached.cwd == cwd &&
		cached.provider == providerID &&
		cached.agent == agentName {
		msgs := make([]contract.SessionMessageInfo, len(cached.messages))
		copy(msgs, cached.messages)
		sum := cached.summary
		agyTranscriptCacheMu.RUnlock()
		return msgs, sum, nil
	}
	agyTranscriptCacheMu.RUnlock()

	if strings.TrimSpace(agentName) == "" {
		agentName = string(defaultAgent().ID)
	}
	tag := agyShortConvTag(convID)
	messages := make([]contract.SessionMessageInfo, 0, len(steps))
	summary := agySubagentSummary{}
	var anyRunning bool
	var lastStep *agyTranscriptStep

	for i := 0; i < len(steps); i++ {
		step := steps[i]
		tsMs := parseAgyTimestampMs(step.CreatedAt)
		if tsMs > 0 {
			if summary.CreatedMs == 0 || tsMs < summary.CreatedMs {
				summary.CreatedMs = tsMs
			}
			if tsMs > summary.UpdatedMs {
				summary.UpdatedMs = tsMs
			}
		}
		if strings.EqualFold(step.Status, "RUNNING") {
			anyRunning = true
		}
		stepCopy := step
		lastStep = &stepCopy

		switch step.Type {
		case "USER_INPUT":
			text := cleanAgyUserInput(step.Content)
			if text == "" {
				continue
			}
			messages = append(messages, info(contract.SessionMessageUser{
				ID:   contract.SessionMessageID(fmt.Sprintf("agy_%s_u_%d", tag, step.StepIndex)),
				Type: "user",
				Text: text,
				Time: contract.SessionMessageUserTime{Created: float64(tsMs)},
			}))

		case "SYSTEM_MESSAGE":
			text, sender := extractAgySystemMessagePrompt(step.Content)
			if text == "" {
				continue
			}
			if len(messages) == 0 {
				// Step 0 is the delegated subagent prompt; show it as the opening user message.
				messages = append(messages, info(contract.SessionMessageUser{
					ID:   contract.SessionMessageID(fmt.Sprintf("agy_%s_u_%d", tag, step.StepIndex)),
					Type: "user",
					Text: text,
					Time: contract.SessionMessageUserTime{Created: float64(tsMs)},
				}))
			} else {
				desc := acpSingleLine(text, 140)
				meta := map[string]contract.JSONValue{
					"source": {Value: "acp"},
				}
				if sender != "" {
					meta["sender"] = contract.JSONValue{Value: sender}
				}
				messages = append(messages, info(contract.SessionMessageSynthetic{
					ID:          contract.SessionMessageID(fmt.Sprintf("agy_%s_s_%d", tag, step.StepIndex)),
					Type:        "synthetic",
					Text:        text,
					Description: &desc,
					Metadata:    meta,
					Time:        contract.SessionMessageSyntheticTime{Created: float64(tsMs)},
				}))
			}

		case "PLANNER_RESPONSE":
			if step.Model != "" {
				summary.Model = step.Model
			}
			summary.InputTokens += step.InputTokens
			summary.OutputTokens += step.OutputTokens
			summary.CacheRead += step.CacheReadTokens

			msgCreated := float64(tsMs)
			msgCompleted := msgCreated
			parts := make([]contract.SessionMessageAssistantContent, 0, len(step.ToolCalls)+2)

			if thinking := strings.TrimSpace(step.Thinking); thinking != "" {
				parts = append(parts, contentOf(contract.SessionMessageAssistantReasoning{
					Type: "reasoning",
					Text: thinking,
					Time: &contract.SessionMessageAssistantReasoningTime{
						Created:   msgCreated,
						Completed: &msgCompleted,
					},
				}))
			}

			// Pair consecutive GENERIC steps with tool_calls in order.
			consumedGeneric := 0
			for j, tc := range step.ToolCalls {
				decodedArgs := decodeAgyTranscriptArgs(tc.Args)
				var resStep *agyTranscriptStep
				if nextIdx := i + 1 + j; nextIdx < len(steps) && steps[nextIdx].Type == "GENERIC" {
					resStep = &steps[nextIdx]
					consumedGeneric = j + 1
				}

				toolID := fmt.Sprintf("agy_%s_t_%d_%d", tag, step.StepIndex, j)
				toolCreated := msgCreated
				var toolCompleted *float64
				var outputText string
				toolStatus := "running"

				if resStep != nil {
					if strings.EqualFold(resStep.Status, "RUNNING") {
						anyRunning = true
					}
					body, cMs, doneMs := stripAgyToolHeader(resStep.Content)
					outputText = body
					if resStep.Error != "" {
						if outputText != "" {
							outputText += "\n" + resStep.Error
						} else {
							outputText = resStep.Error
						}
					}
					if cMs > 0 {
						toolCreated = float64(cMs)
					} else if stepTs := parseAgyTimestampMs(resStep.CreatedAt); stepTs > 0 {
						toolCreated = float64(stepTs)
					}
					if doneMs > 0 {
						val := float64(doneMs)
						toolCompleted = &val
						if doneMs > summary.UpdatedMs {
							summary.UpdatedMs = doneMs
						}
						if val > msgCompleted {
							msgCompleted = val
						}
					} else if !strings.EqualFold(resStep.Status, "RUNNING") && toolCreated > 0 {
						val := toolCreated
						toolCompleted = &val
					}
					switch strings.ToUpper(strings.TrimSpace(resStep.Status)) {
					case "RUNNING":
						toolStatus = "running"
					case "ERROR", "FAILED":
						toolStatus = "failed"
					default:
						if resStep.ExitCode != nil && *resStep.ExitCode != 0 {
							toolStatus = "failed"
						} else {
							toolStatus = "completed"
						}
					}
					lastStep = resStep
				}

				projected := acpProjectToolEx(acpToolSource{
					RawName: tc.Name,
					Title:   "Run " + tc.Name,
					CWD:     cwd,
					Input:   decodedArgs,
					Output:  outputText,
				})
				meta := map[string]contract.JSONValue{
					"acp": {Value: true},
				}
				for k, v := range projected.Metadata {
					meta[k] = contract.JSONValue{Value: v}
				}
				// If this child itself invoked a nested agy subagent, propagate its conversationId.
				if projected.Name == "subagent" {
					if nestedCID, nestedLP := extractAgySubagentRefFromOutput(outputText); nestedCID != "" {
						meta["acpConversationID"] = contract.JSONValue{Value: nestedCID}
						if abs := agyTranscriptAbsPath(nestedCID, nestedLP); abs != "" {
							meta["acpLogPath"] = contract.JSONValue{Value: abs}
						}
					}
				}

				inputVals := jsonValues(projected.Input)
				var state contract.SessionMessageToolState
				switch toolStatus {
				case "running":
					state = contract.SessionMessageToolState{Value: contract.SessionMessageToolStateRunning{
						Status:   "running",
						Input:    inputVals,
						Metadata: meta,
					}}
				case "failed":
					errMsg := strings.TrimSpace(capToolOutputUTF8(outputText, maxProjectedToolOutputBytes))
					if errMsg == "" {
						errMsg = "Tool failed"
					}
					state = contract.SessionMessageToolState{Value: contract.SessionMessageToolStateError{
						Status:   "error",
						Input:    inputVals,
						Error:    contract.SessionStructuredError{Type: "tool.execution", Message: errMsg},
						Metadata: meta,
					}}
				default:
					outText := capToolOutputUTF8(outputText, maxProjectedToolOutputBytes)
					if strings.TrimSpace(outText) == "" {
						outText = "(no output)"
					}
					state = contract.SessionMessageToolState{Value: contract.SessionMessageToolStateCompleted{
						Status:   "completed",
						Input:    inputVals,
						Metadata: meta,
						Content:  []contract.ToolContent{{Value: contract.ToolTextContent{Type: "text", Text: outText}}},
					}}
				}

				parts = append(parts, contentOf(contract.SessionMessageAssistantTool{
					Type:     "tool",
					ID:       toolID,
					Name:     projected.Name,
					State:    state,
					Time:     contract.SessionMessageAssistantToolTime{Created: toolCreated, Completed: toolCompleted},
					Executed: boolPtr(true),
				}))

				// Capture send_message summary as fallback FinalSummary.
				if strings.EqualFold(strings.TrimSpace(tc.Name), "send_message") {
					if msg := strings.TrimSpace(firstNonEmptyString(decodedArgs, "Message", "message")); msg != "" {
						summary.FinalSummary = msg
					}
				}
			}
			i += consumedGeneric

			if contentText := strings.TrimSpace(step.Content); contentText != "" {
				parts = append(parts, contentOf(contract.SessionMessageAssistantText{
					Type: "text",
					Text: contentText,
				}))
				summary.FinalSummary = contentText
			}

			if len(parts) == 0 {
				continue
			}

			msg := &contract.SessionMessageAssistant{
				ID:      contract.SessionMessageID(fmt.Sprintf("agy_%s_a_%d", tag, step.StepIndex)),
				Type:    "assistant",
				Agent:   contract.AgentID(agentName),
				Content: parts,
				Time: contract.SessionMessageAssistantTime{
					Created:   msgCreated,
					Completed: &msgCompleted,
					Streamed:  &msgCompleted,
				},
			}
			if step.Model != "" {
				msg.Model = contract.ModelRef{
					ProviderID: contract.ProviderID(providerID),
					ID:         step.Model,
				}
			}
			if step.InputTokens > 0 || step.OutputTokens > 0 || step.CacheReadTokens > 0 {
				msg.Tokens = &contract.TokenUsageInfo{
					Input:  float64(step.InputTokens),
					Output: float64(step.OutputTokens),
					Cache: contract.TokenUsageInfoCache{
						Read: float64(step.CacheReadTokens),
					},
				}
			}
			messages = append(messages, info(msg))
		}
	}

	if summary.CreatedMs == 0 {
		summary.CreatedMs = stat.ModTime().UnixMilli()
	}
	if summary.UpdatedMs == 0 {
		summary.UpdatedMs = stat.ModTime().UnixMilli()
	}

	// Determine whether the subagent is still running or settled.
	switch {
	case anyRunning:
		summary.Status = "running"
	case lastStep == nil:
		summary.Status = "running"
	case lastStep.Type == "PLANNER_RESPONSE":
		switch {
		case strings.EqualFold(lastStep.Status, "ERROR"):
			summary.Status = "failed"
		case len(lastStep.ToolCalls) > 0:
			if time.Since(stat.ModTime()) < agyRunningStaleWindow {
				summary.Status = "running"
			} else {
				summary.Status = "succeeded"
			}
		default:
			summary.Status = "succeeded"
		}
	case lastStep.Type == "GENERIC" || lastStep.Type == "SYSTEM_MESSAGE" || lastStep.Type == "USER_INPUT":
		if time.Since(stat.ModTime()) < agyRunningStaleWindow {
			summary.Status = "running"
		} else if strings.EqualFold(lastStep.Status, "ERROR") {
			summary.Status = "failed"
		} else {
			summary.Status = "succeeded"
		}
	default:
		summary.Status = "succeeded"
	}

	if summary.Status == "succeeded" || summary.Status == "failed" {
		messages = append(messages, info(contract.SessionMessageIdle{
			ID:      contract.SessionMessageID(fmt.Sprintf("agy_%s_idle", tag)),
			Type:    "idle",
			Outcome: summary.Status,
			Time:    contract.SessionMessageIdleTime{Created: float64(summary.UpdatedMs)},
		}))
	}

	// Store in bounded mtime+size cache.
	agyTranscriptCacheMu.Lock()
	if len(agyTranscriptCache) >= agyTranscriptCacheMaxEntries {
		clear(agyTranscriptCache)
	}
	cachedCopy := make([]contract.SessionMessageInfo, len(messages))
	copy(cachedCopy, messages)
	agyTranscriptCache[cacheKey] = &agyCachedProjection{
		modTime:  modNano,
		size:     size,
		cwd:      cwd,
		provider: providerID,
		agent:    agentName,
		messages: cachedCopy,
		summary:  summary,
	}
	agyTranscriptCacheMu.Unlock()

	return messages, summary, nil
}

// findLinkedACPSubagentSessions returns maps of acpConversationID -> pinecodeSessionID
// and toolCallID -> pinecodeSessionID for existing child sessions of parentID.
func findLinkedACPSubagentSessions(db *gorm.DB, parentID string) (byConv, byTool map[string]string) {
	byConv = map[string]string{}
	byTool = map[string]string{}
	if db == nil || strings.TrimSpace(parentID) == "" {
		return byConv, byTool
	}
	var rows []model.SessionModel
	if err := db.Select("id", "metadata").
		Where("parent_id = ? AND metadata LIKE ?", parentID, "%\"acpSubagent\"%").
		Order("time_created ASC").
		Find(&rows).Error; err != nil {
		return byConv, byTool
	}
	for _, r := range rows {
		b, ok := parseAgySubagentBinding(parseMetadataMap(r.Metadata))
		if !ok {
			continue
		}
		if b.ConversationID != "" {
			byConv[b.ConversationID] = r.ID
		}
		if b.ToolCallID != "" {
			byTool[b.ToolCallID] = r.ID
		}
	}
	return byConv, byTool
}

// enrichACPSubagentTools attaches agy child transcript metadata (and any already
// linked PineCode child sessionID) to projected "subagent" tools in a parent
// ACP session, keeping GET /messages strictly read-only.
func enrichACPSubagentTools(db *gorm.DB, sessionRow *model.SessionModel, messages []contract.SessionMessageInfo) {
	if sessionRow == nil || len(messages) == 0 {
		return
	}
	meta := parseMetadataMap(sessionRow.Metadata)
	providerID, parentConvIDs := extractParentAgyConvIDs(meta)
	if len(parentConvIDs) == 0 {
		// Also support nested subagent sessions whose own metadata holds acpSubagent.
		if b, ok := parseAgySubagentBinding(meta); ok && b.Kind == acpSubagentKindAgy {
			parentConvIDs = []string{b.ConversationID}
			providerID = b.ProviderID
		}
	}
	if len(parentConvIDs) == 0 {
		return
	}

	// Quick check: do any projected messages contain a subagent tool missing sessionID?
	hasCandidate := false
	for _, m := range messages {
		assistant, ok := m.Value.(*contract.SessionMessageAssistant)
		if !ok {
			continue
		}
		for _, part := range assistant.Content {
			tool, ok := part.Value.(contract.SessionMessageAssistantTool)
			if ok && tool.Name == "subagent" {
				hasCandidate = true
				break
			}
		}
		if hasCandidate {
			break
		}
	}
	if !hasCandidate {
		return
	}

	invocations := resolveAgySubagentsFromParent(parentConvIDs)
	linkedByConv, linkedByTool := findLinkedACPSubagentSessions(db, sessionRow.ID)
	used := map[int]bool{}

	for _, m := range messages {
		assistant, ok := m.Value.(*contract.SessionMessageAssistant)
		if !ok {
			continue
		}
		for idx, part := range assistant.Content {
			tool, ok := part.Value.(contract.SessionMessageAssistantTool)
			if !ok || tool.Name != "subagent" {
				continue
			}

			inputMap, metaMap, outputText := toolStateFields(tool.State)
			if metaMap == nil {
				continue
			}
			// Native PineCode subagents already carry their own sessionID.
			if existingSID, ok := metaMap["sessionID"]; ok && stringOf(existingSID.Value) != "" {
				continue
			}

			role := firstNonEmptyString(inputMap, "Role", "agent", "TypeName")
			typeName := firstNonEmptyString(inputMap, "TypeName")
			prompt := firstNonEmptyString(inputMap, "Prompt", "prompt")
			desc := firstNonEmptyString(inputMap, "description")

			convID := stringOf(metaMap["acpConversationID"].Value)
			logPath := stringOf(metaMap["acpLogPath"].Value)
			var reportText string

			if convID == "" {
				convID, logPath = extractAgySubagentRefFromOutput(outputText)
			}
			if convID == "" && len(invocations) > 0 {
				if inv, matched := matchAgySubagentInvocation(role, typeName, prompt, desc, invocations, used); matched {
					convID = inv.ConversationID
					logPath = inv.LogPath
					reportText = inv.ReportText
				}
			}

			if convID != "" {
				metaMap["acpConversationID"] = contract.JSONValue{Value: convID}
				if abs := agyTranscriptAbsPath(convID, logPath); abs != "" {
					metaMap["acpLogPath"] = contract.JSONValue{Value: abs}
				}
				if linkedID := linkedByConv[convID]; linkedID != "" {
					metaMap["sessionID"] = contract.JSONValue{Value: linkedID}
				}
				// Surface real child status & fallback output summary from transcript.
				if _, sum, err := projectAgySubagentTranscript(convID, logPath, sessionRow.Directory, providerID, role); err == nil {
					if sum.Status != "" {
						metaMap["acpSubagentStatus"] = contract.JSONValue{Value: sum.Status}
					}
					if reportText == "" && sum.FinalSummary != "" {
						reportText = sum.FinalSummary
					}
				}
			}
			if _, hasSID := metaMap["sessionID"]; !hasSID {
				if linkedID := linkedByTool[tool.ID]; linkedID != "" {
					metaMap["sessionID"] = contract.JSONValue{Value: linkedID}
				}
			}

			// If tool output was empty ("(no output)") and we have the subagent's report/final summary, fill it in.
			if completed, ok := tool.State.Value.(contract.SessionMessageToolStateCompleted); ok {
				completed.Metadata = metaMap
				if reportText != "" && (strings.TrimSpace(outputText) == "" || strings.TrimSpace(outputText) == "(no output)") {
					completed.Content = []contract.ToolContent{{
						Value: contract.ToolTextContent{
							Type: "text",
							Text: capToolOutputUTF8(reportText, maxProjectedToolOutputBytes),
						},
					}}
				}
				tool.State.Value = completed
				assistant.Content[idx] = contentOf(tool)
			} else if running, ok := tool.State.Value.(contract.SessionMessageToolStateRunning); ok {
				running.Metadata = metaMap
				tool.State.Value = running
				assistant.Content[idx] = contentOf(tool)
			} else if failed, ok := tool.State.Value.(contract.SessionMessageToolStateError); ok {
				failed.Metadata = metaMap
				tool.State.Value = failed
				assistant.Content[idx] = contentOf(tool)
			}
		}
	}
}

func toolStateFields(state contract.SessionMessageToolState) (input map[string]any, meta map[string]contract.JSONValue, output string) {
	extractInput := func(raw map[string]contract.JSONValue) map[string]any {
		out := make(map[string]any, len(raw))
		for k, v := range raw {
			out[k] = v.Value
		}
		return out
	}
	switch v := state.Value.(type) {
	case contract.SessionMessageToolStateCompleted:
		if v.Metadata == nil {
			v.Metadata = map[string]contract.JSONValue{}
		}
		var outBuf strings.Builder
		for _, c := range v.Content {
			if tc, ok := c.Value.(contract.ToolTextContent); ok {
				outBuf.WriteString(tc.Text)
			}
		}
		return extractInput(v.Input), v.Metadata, outBuf.String()
	case contract.SessionMessageToolStateRunning:
		if v.Metadata == nil {
			v.Metadata = map[string]contract.JSONValue{}
		}
		return extractInput(v.Input), v.Metadata, ""
	case contract.SessionMessageToolStateError:
		if v.Metadata == nil {
			v.Metadata = map[string]contract.JSONValue{}
		}
		return extractInput(v.Input), v.Metadata, v.Error.Message
	default:
		return nil, nil, ""
	}
}

// overlayAgySubagentSessionInfo overlays live transcript status/timestamps/model
// onto a child SessionInfo DTO backed by an agy subagent transcript.
func overlayAgySubagentSessionInfo(row model.SessionModel, dto *contract.SessionInfo) {
	if dto == nil {
		return
	}
	b, ok := parseAgySubagentBinding(parseMetadataMap(row.Metadata))
	if !ok || b.Kind != acpSubagentKindAgy {
		return
	}
	_, sum, err := projectAgySubagentTranscript(b.ConversationID, b.LogPath, row.Directory, b.ProviderID, row.AgentID)
	if err != nil {
		return
	}
	if sum.CreatedMs > 0 {
		dto.Time.Created = float64(sum.CreatedMs)
	}
	if sum.UpdatedMs > 0 {
		dto.Time.Updated = float64(sum.UpdatedMs)
	}
	if sum.Status == "succeeded" || sum.Status == "failed" {
		outcome := sum.Status
		dto.Outcome = &outcome
		idleTs := float64(sum.UpdatedMs)
		dto.Time.Idle = &idleTs
	} else {
		dto.Outcome = nil
		dto.Time.Idle = nil
	}
	if sum.Model != "" {
		providerID := b.ProviderID
		if providerID == "" && dto.Model != nil {
			providerID = string(dto.Model.ProviderID)
		}
		dto.Model = &contract.ModelRef{
			ProviderID: contract.ProviderID(providerID),
			ID:         sum.Model,
		}
	}
	if sum.InputTokens > 0 || sum.OutputTokens > 0 || sum.CacheRead > 0 {
		dto.Tokens = contract.TokenUsageInfo{
			Input:  float64(sum.InputTokens),
			Output: float64(sum.OutputTokens),
			Cache: contract.TokenUsageInfoCache{
				Read: float64(sum.CacheRead),
			},
		}
	}
}

// sessionACPSubagentOpen idempotently creates or reuses a PineCode child
// session linked to an external ACP (agy) subagent transcript so the UI can
// open it in the native read-only subagent session view.
func (d Deps) sessionACPSubagentOpen(in any) (any, error) {
	req, ok := in.(*contract.SessionACPSubagentOpenRequest)
	if !ok {
		return nil, humaBadRequest("invalid ACP subagent open request")
	}
	parentID := string(req.SessionID)
	convID := strings.TrimSpace(req.Body.ACPConversationID)
	if !isValidAgyConvID(convID) {
		return nil, humaBadRequest("valid acpConversationID is required")
	}

	db, err := d.db()
	if err != nil {
		return nil, err
	}
	parentRow, err := session.Get(db, parentID)
	if errors.Is(err, session.ErrNotFound) {
		return nil, sessionNotFound(parentID)
	}
	if err != nil {
		return nil, err
	}

	logPath := agyTranscriptAbsPath(convID, req.Body.LogPath)
	if logPath == "" {
		return nil, humaBadRequest("unable to resolve agy transcript path")
	}
	if _, _, err := readAgyTranscriptSteps(convID, logPath); err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, humaNotFound("agy subagent transcript not found")
		}
		return nil, humaBadRequest("unable to read agy subagent transcript: " + err.Error())
	}

	// Reuse existing child session for this (parentID, convID) if already created.
	linkedByConv, _ := findLinkedACPSubagentSessions(db, parentID)
	if existingID := linkedByConv[convID]; existingID != "" {
		if existing, getErr := session.Get(db, existingID); getErr == nil && existing != nil {
			dto := sessionDTO(*existing)
			overlayAgySubagentSessionInfo(*existing, &dto)
			out := &contract.SessionACPSubagentOpenResponse{}
			out.Body.Data = dto
			out.Body.Created = false
			return out, nil
		}
	}

	parentMeta := parseMetadataMap(parentRow.Metadata)
	providerID, parentConvIDs := extractParentAgyConvIDs(parentMeta)
	parentConvID := ""
	if len(parentConvIDs) > 0 {
		parentConvID = parentConvIDs[0]
	} else if pb, ok := parseAgySubagentBinding(parentMeta); ok {
		parentConvID = pb.ConversationID
		if providerID == "" {
			providerID = pb.ProviderID
		}
	}

	role := strings.TrimSpace(req.Body.Role)
	title := strings.TrimSpace(req.Body.Title)
	if title == "" {
		title = role
	}
	if title == "" {
		title = agyDefaultSubagentTitleFallback + " · " + agyShortConvTag(convID)
	}
	agentID := role
	if agentID == "" {
		agentID = "subagent"
	}

	_, sum, _ := projectAgySubagentTranscript(convID, logPath, parentRow.Directory, providerID, agentID)

	modelRaw := json.RawMessage(parentRow.Model)
	if sum.Model != "" && providerID != "" {
		if enc, mErr := json.Marshal(contract.ModelRef{
			ProviderID: contract.ProviderID(providerID),
			ID:         sum.Model,
		}); mErr == nil {
			modelRaw = enc
		}
	}

	binding := acpSubagentBinding{
		Kind:                 acpSubagentKindAgy,
		ConversationID:       convID,
		LogPath:              logPath,
		ParentConversationID: parentConvID,
		ProviderID:           providerID,
		ToolCallID:           strings.TrimSpace(req.Body.ToolCallID),
		Role:                 role,
		Prompt:               acpCutString(strings.TrimSpace(req.Body.Prompt), 4096),
	}
	metaRaw, _ := json.Marshal(map[string]any{
		"acpSubagent": binding,
	})

	d.Runs.workspace.Lock()
	defer d.Runs.workspace.Unlock()

	// Re-check inside workspace lock to avoid duplicate creation on concurrent clicks.
	linkedByConv, _ = findLinkedACPSubagentSessions(db, parentID)
	if existingID := linkedByConv[convID]; existingID != "" {
		if existing, getErr := session.Get(db, existingID); getErr == nil && existing != nil {
			dto := sessionDTO(*existing)
			overlayAgySubagentSessionInfo(*existing, &dto)
			out := &contract.SessionACPSubagentOpenResponse{}
			out.Body.Data = dto
			out.Body.Created = false
			return out, nil
		}
	}

	created, err := session.Create(db, session.CreateInput{
		ParentID:  parentRow.ID,
		Title:     title,
		Directory: parentRow.Directory,
		AgentID:   agentID,
		Model:     modelRaw,
		Metadata:  metaRaw,
	})
	if err != nil {
		return nil, err
	}

	if d.MsgCache != nil {
		d.MsgCache.InvalidateSession(parentID)
	}
	contract.PublishLocatedEvent("session.created", created.Directory, map[string]any{
		"sessionID": created.ID,
		"parentID":  parentRow.ID,
	})

	dto := sessionDTO(*created)
	overlayAgySubagentSessionInfo(*created, &dto)
	out := &contract.SessionACPSubagentOpenResponse{}
	out.Body.Data = dto
	out.Body.Created = true
	return out, nil
}

func acpCutString(s string, maxBytes int) string {
	if len(s) <= maxBytes || maxBytes <= 0 {
		return s
	}
	return capToolOutputUTF8(s, maxBytes)
}

func hasRunningACPSubagent(messages []contract.SessionMessageInfo) bool {
	for _, m := range messages {
		assistant, ok := m.Value.(*contract.SessionMessageAssistant)
		if !ok {
			continue
		}
		for _, part := range assistant.Content {
			tool, ok := part.Value.(contract.SessionMessageAssistantTool)
			if !ok || tool.Name != "subagent" {
				continue
			}
			_, metaMap, _ := toolStateFields(tool.State)
			if metaMap != nil && stringOf(metaMap["acpSubagentStatus"].Value) == "running" {
				return true
			}
		}
	}
	return false
}
