package contractimpl

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"slices"
	"strings"
	"sync"

	"gorm.io/gorm"

	piagent "github.com/PaienNate/pineagent"

	"auth/api/contract"
	"auth/internal/core/agent"
	hookspkg "auth/internal/core/hooks"
	"auth/internal/core/prompts"
	"auth/internal/llm"
	"auth/internal/workspace/jobs"
	"auth/model"
	"auth/service/provider"
	"auth/service/session"
)

// defaultContextWindow is the budget a fold measures against when neither the
// model's settings, its provider, the models.dev catalog, nor family heuristics
// report a window. Without one there is no way to say the context is "close to
// full", so a fold would never be due.
const defaultContextWindow = 256_000

// errNothingToCompact reports a fold with no whole turn to remove.
var errNothingToCompact = errors.New("nothing to compact")

// compactionData is the payload of a "compaction" session entry.
//
// It is appended, never written over: the log stays append-only, and this entry
// points back at the last message a replay still sends.
type compactionData struct {
	Summary          string             `json:"summary"`
	FirstKeptEntryID string             `json:"firstKeptEntryID"`
	TokensBefore     int                `json:"tokensBefore,omitempty"`
	Model            *contract.ModelRef `json:"model,omitempty"`
	Tokens           map[string]any     `json:"tokens,omitempty"`
	Cost             float64            `json:"cost,omitempty"`
	Status           string             `json:"status"`
	Reason           string             `json:"reason"`
	// ReadFiles and ModifiedFiles are the files the folded prefix named, carried
	// forward so a second fold does not forget what the first one covered. They
	// are recorded rather than summarized: a model asked to list files invents
	// them, and an invented path reads exactly like a real one.
	ReadFiles     []string `json:"readFiles,omitempty"`
	ModifiedFiles []string `json:"modifiedFiles,omitempty"`
	// BackgroundWork captures active or unconsumed background shell jobs at fold
	// time so the post-compaction model does not forget running dev servers or
	// builds.
	BackgroundWork string `json:"backgroundWork,omitempty"`
}

// compactionFold is the last finished fold a replay starts from.
type compactionFold struct {
	// Start is the index in the log where the replayed tail begins.
	Start int
	// EntryIndex is the index of the compaction row itself in rows (-1 if none).
	// Kept assistant messages predating EntryIndex carry stale pre-compaction
	// Usage.Input and must have their Usage cleared during replay so ContextTokens
	// does not immediately re-trigger compaction.
	EntryIndex int
	// Summary is the distilled prefix, empty on a log that was never folded.
	Summary string
	// Files are the files the folded prefix named.
	Files agent.FileOperations
	// BackgroundWork summarizes active/unconsumed background jobs carried over.
	BackgroundWork string
}

// compactionWindow reads the last finished fold out of a session log.
//
// A log that was never folded returns the zero fold, which starts a replay at
// the first row with no summary in front of it.
func compactionWindow(rows []model.SessionEntryModel) compactionFold {
	fold := compactionFold{EntryIndex: -1}

	for index, row := range rows {
		if row.Type != "compaction" {
			continue
		}
		var data compactionData
		if json.Unmarshal([]byte(row.Data), &data) != nil {
			continue
		}
		if data.Status != "" && data.Status != "completed" {
			continue
		}
		if strings.TrimSpace(data.Summary) == "" {
			continue
		}

		// A retain-none fold points at itself, so its replay starts after it.
		from := index + 1
		if data.FirstKeptEntryID != "" && data.FirstKeptEntryID != row.ID {
			for i := range index {
				if rows[i].ID == data.FirstKeptEntryID {
					from = i
					break
				}
			}
		}
		fold = compactionFold{
			Start:      from,
			EntryIndex: index,
			Summary:    data.Summary,
			Files: agent.FileOperations{
				Read:     data.ReadFiles,
				Modified: data.ModifiedFiles,
			},
			BackgroundWork: data.BackgroundWork,
		}
	}

	return fold
}

// replayItems is the replayed window, keeping the entry ids a fold points at.
func replayItems(db *gorm.DB, sessionID string) ([]agent.Item, compactionFold, error) {
	return replayItemsExcluding(db, sessionID, nil)
}

func replayItemsExcluding(db *gorm.DB, sessionID string, excludeIDs map[string]bool) ([]agent.Item, compactionFold, error) {
	rows, err := session.ListEntries(db, sessionID, "desc", replayLimit)
	if err != nil {
		return nil, compactionFold{}, err
	}
	slices.Reverse(rows)
	fold := compactionWindow(rows)

	items := make([]agent.Item, 0, len(rows))
	for offset, row := range rows[fold.Start:] {
		if row.Type != "message" {
			continue
		}
		if len(excludeIDs) > 0 && excludeIDs[row.ID] {
			continue
		}
		message, decodeErr := piagent.DecodeAgentMessage(json.RawMessage(row.Data))
		if decodeErr != nil {
			// One unreadable row must not refuse the turn: skip it and let the
			// rest of the conversation carry on.
			continue
		}
		// Assistant messages kept verbatim from before the latest compaction entry
		// still hold their pre-compaction Usage.Input, and ACP assistants report
		// the ACP agent's own internal context size rather than this transcript's.
		// Clear both on the in-memory replay copy so agent.ContextTokens estimates
		// the messages actually replayed instead of immediately re-triggering
		// compaction (especially after switching from ACP back to a regular model).
		if asst, ok := message.(piagent.AssistantMessage); ok {
			if (fold.EntryIndex >= 0 && fold.Start+offset < fold.EntryIndex) || asst.API == "acp" {
				asst.Usage = piagent.Usage{}
				message = asst
			}
		}
		items = append(items, agent.Item{EntryID: row.ID, Message: message})
	}

	items = stripSyntheticACPTools(items)
	// Never start a replay on orphan ToolResultMessages (e.g. when replayLimit
	// sliced off the calling AssistantMessage or a corrupt assistant row was skipped).
	for len(items) > 0 && items[0].Message.Role() == "toolResult" {
		items = items[1:]
	}
	return items, fold, nil
}

// stripSyntheticACPTools drops legacy coddyimport synthetic ACP toolCall blocks
// and their paired toolResult rows (IDs prefixed with "acp_") from replay.
// Native PineCode ACP turns store agentTools outside piagent's content blocks;
// stripping legacy synthetic rows keeps UI transcripts untouched while stopping
// megabytes of internal ACP tool logs from bloating LLM/ACP replay.
func stripSyntheticACPTools(items []agent.Item) []agent.Item {
	hasACP := false
	for _, item := range items {
		switch m := item.Message.(type) {
		case piagent.ToolResultMessage:
			if strings.HasPrefix(m.ToolCallID, "acp_") {
				hasACP = true
			}
		case piagent.AssistantMessage:
			for _, block := range m.Content {
				if call, ok := block.(piagent.ToolCall); ok && strings.HasPrefix(call.ID, "acp_") {
					hasACP = true
					break
				}
			}
		}
		if hasACP {
			break
		}
	}
	if !hasACP {
		return items
	}

	out := make([]agent.Item, 0, len(items))
	for _, item := range items {
		switch m := item.Message.(type) {
		case piagent.ToolResultMessage:
			if strings.HasPrefix(m.ToolCallID, "acp_") {
				continue
			}
			out = append(out, item)
		case piagent.AssistantMessage:
			filtered := make(piagent.ContentList, 0, len(m.Content))
			changed := false
			for _, block := range m.Content {
				if call, ok := block.(piagent.ToolCall); ok && strings.HasPrefix(call.ID, "acp_") {
					changed = true
					continue
				}
				filtered = append(filtered, block)
			}
			if changed {
				m.Content = filtered
				item.Message = m
			}
			out = append(out, item)
		default:
			out = append(out, item)
		}
	}
	return out
}

// replayMessages turns the stored log back into agent messages.
//
// A fold is honoured here: the replay starts at the boundary the last
// compaction left, and opens with its summary. Only message entries replay;
// every other type is state about the log, not something a model reads.
func replayMessages(db *gorm.DB, sessionID string) ([]piagent.AgentMessage, error) {
	return replayMessagesExcluding(db, sessionID, nil)
}

func replayMessagesExcluding(db *gorm.DB, sessionID string, excludeIDs map[string]bool) ([]piagent.AgentMessage, error) {
	items, fold, err := replayItemsExcluding(db, sessionID, excludeIDs)
	if err != nil {
		return nil, err
	}

	messages := make([]piagent.AgentMessage, 0, len(items)+1)
	if fold.Summary != "" {
		messages = append(messages, agent.SummaryMessageWithBackground(fold.Summary, fold.Files, fold.BackgroundWork))
	}
	for _, item := range items {
		messages = append(messages, item.Message)
	}

	// The operator's cap on how much history a turn replays, in messages. It is
	// a backstop for a session that is long but never quite due for a fold, and
	// it cuts at a user message so a tool call keeps its results.
	return trimReplay(messages, agentConfig().Compaction.Limit), nil
}

// compactionSettings is what one fold runs with.
type compactionSettings struct {
	inputID, reason string
	// keepRecentTokens is how much of the newest conversation stays verbatim.
	keepRecentTokens int
	// contextWindow bounds both keepRecentTokens and the summarizer input budget.
	contextWindow int
	// force folds even when no whole turn fits the budget (a manual /compact).
	force bool
	// model names the summarizer, for the entry's own record.
	model      string
	providerID string
	// excludeIDs omits newly claimed prompts that belong to the incoming turn so
	// pre-turn compaction folds prior history without summarizing or duplicating
	// the prompt about to be dispatched.
	excludeIDs map[string]bool
	// firstPendingID points at the first excluded incoming prompt entry so a
	// retain-none fold still keeps the incoming turn visible on future replays.
	firstPendingID string
	// jobs optionally supplies live session background jobs to carry across the
	// compaction boundary inside <background-work>.
	jobs *jobs.Manager
	// speculative optionally supplies a pre-warmed summary generated in the
	// background before the hard threshold was hit.
	speculative *speculativeCompactor
}

// renderBackgroundWork formats active or recently finished background jobs for
// sessionID so post-compaction turns retain awareness of running processes.
func renderBackgroundWork(mgr *jobs.Manager, sessionID string) string {
	if mgr == nil || strings.TrimSpace(sessionID) == "" {
		return ""
	}
	snaps := mgr.List(jobs.ListFilter{SessionID: sessionID})
	if len(snaps) == 0 {
		return ""
	}
	var b strings.Builder
	count := 0
	for _, s := range snaps {
		if s.Status != jobs.StatusRunning && s.Consumed {
			continue
		}
		cmd := strings.TrimSpace(s.Command)
		if len(cmd) > 160 {
			cmd = cmd[:160] + "..."
		}
		fmt.Fprintf(&b, "- job_id=%s status=%s", s.ID, s.Status)
		if s.Status != jobs.StatusRunning {
			fmt.Fprintf(&b, " exit=%d", s.ExitCode)
		}
		if s.PTY {
			b.WriteString(" pty=true")
		}
		fmt.Fprintf(&b, " cmd=%q\n", cmd)
		count++
		if count >= 12 {
			break
		}
	}
	return strings.TrimRight(b.String(), "\n")
}

// runCompaction folds the conversation and appends the entry that records it.
//
// The summary is generated before the entry is written: a failed summarization
// leaves the log exactly as it was, so a retry has nothing to undo.
func runCompaction(
	ctx context.Context,
	db *gorm.DB,
	sessionID string,
	summarizer llm.Provider,
	settings compactionSettings,
) (result agent.Result, runErr error) {
	items, previous, err := replayItemsExcluding(db, sessionID, settings.excludeIDs)
	if err != nil {
		return agent.Result{}, err
	}
	if len(items) == 0 {
		return agent.Result{}, errNothingToCompact
	}

	keepRecent := agent.EffectiveKeepRecentTokens(settings.contextWindow, settings.keepRecentTokens)
	cut, ok := agent.FindCut(items, keepRecent)
	if !ok {
		if !settings.force {
			return agent.Result{}, errNothingToCompact
		}
		// A manual fold of a session shorter than the budget: summarize all of
		// it and keep nothing verbatim.
		cut = len(items)
	}
	if cut <= 0 || cut > len(items) {
		return agent.Result{}, errNothingToCompact
	}

	toFold := items[:cut]
	// Empty system messages (tool-change declarations) carry no transcript text.
	// Refuse early rather than sending an empty user body to the summarizer.
	if strings.TrimSpace(agent.Transcript(toFold)) == "" && strings.TrimSpace(previous.Summary) == "" {
		return agent.Result{}, errNothingToCompact
	}
	tokensBefore := agent.EstimateMessages(agent.MessagesOf(items))

	// What the folded range touched, on top of what the previous fold already
	// recorded. This is read off the tool calls, never asked of the summarizer:
	// it is a fact about the log, so it must not depend on a model reporting it.
	files := agent.ExtractFileOperations(toFold).Merge(previous.Files)

	id := settings.inputID
	if id == "" {
		id = newMessageID()
	}
	reason := settings.reason
	if reason == "" {
		reason = "auto"
	}
	contract.PublishTypedEvent("session.compaction.started", map[string]any{"sessionID": sessionID, "inputID": id, "reason": reason})
	defer func() {
		if runErr != nil {
			contract.PublishTypedEvent("session.compaction.failed", map[string]any{"sessionID": sessionID, "inputID": id, "reason": reason, "error": structuredFailure(runErr.Error())})
		}
	}()
	templates, err := readTemplates(db)
	if err != nil {
		return agent.Result{}, err
	}

	// An operator may refuse a fold: a deployment that captures raw transcripts
	// would never see the part a summary replaced. A refusal is not an error — the
	// session carries on with the context it already has, which is what happened
	// before compaction existed. The empty result is how the caller tells the two
	// apart; no entry means no fold.
	var sessionDir string
	_ = db.Model(&model.SessionModel{}).Where("id = ?", sessionID).Select("directory").Scan(&sessionDir).Error
	if refused, why := refusedByHook(ctx, turnHooks(sessionDir), hookspkg.EventPreCompact, hookspkg.Input{
		SessionID:  sessionID,
		ProjectDir: sessionDir,
		Trigger:    reason,
	}); refused {
		contract.PublishTypedEvent("session.compaction.ended", map[string]any{
			"sessionID": sessionID, "reason": reason, "refused": why,
		})
		log.Printf("compaction for %s refused by a PreCompact hook: %s", sessionID, why)

		return agent.Result{}, nil
	}

	var (
		summary  string
		response *llm.Response
	)
	lastFoldedID := toFold[len(toFold)-1].EntryID
	if settings.speculative != nil {
		if cached, ok := settings.speculative.Take(lastFoldedID, previous.Summary); ok {
			summary = cached.summary
			response = cached.response
		}
	}
	if summary == "" {
		key := "summary"
		if previous.Summary != "" {
			key = "summary-update"
		}
		sysPrompt := prompts.Source(key, templates.Overrides)
		budgetWindow := settings.contextWindow
		for attempt := range 3 {
			messages := agent.SummaryRequestWithBudget(toFold, previous.Summary, budgetWindow)
			messages[0].Content = sysPrompt
			response, err = summarizer.Complete(ctx, messages, nil)
			if err == nil {
				break
			}
			if !llm.IsContextOverflow(err) || attempt == 2 {
				return agent.Result{}, fmt.Errorf("summarize: %w", err)
			}
			// Progressively halve the summarizer input budget on overflow so
			// compaction can recover even on smaller-window models.
			if budgetWindow <= 0 {
				budgetWindow = 64_000
			} else {
				budgetWindow /= 2
			}
			if budgetWindow < 8_000 {
				budgetWindow = 8_000
			}
		}
		summary = strings.TrimSpace(response.Content)
	}
	if summary == "" {
		return agent.Result{}, errors.New("summarize: the model returned no summary")
	}
	// Folding a few short messages into a structured summary makes the context
	// bigger: the summary has a fixed cost of its own. Such a fold only loses
	// detail, so it is quietly skipped unless the caller forced compaction.
	if !settings.force && !agent.WorthFolding(toFold, summary) {
		contract.PublishTypedEvent("session.compaction.ended", map[string]any{
			"sessionID": sessionID, "reason": reason, "refused": "not_worth_folding",
		})
		return agent.Result{}, nil
	}

	// A fold that keeps nothing points at its own entry (or at the incoming
	// turn's first entry when folding before a newly claimed prompt), so the
	// replay that follows it starts clean without hiding the incoming prompt.
	firstKept := id
	if cut < len(items) {
		firstKept = items[cut].EntryID
	} else if settings.firstPendingID != "" {
		firstKept = settings.firstPendingID
	}

	usage := piagent.Usage{
		Input:     response.InputTokens,
		Output:    response.OutputTokens,
		CacheRead: response.CachedInputTokens,
	}
	if response.ReasoningTokens > 0 {
		r := response.ReasoningTokens
		usage.Reasoning = &r
	}
	tokens := tokensOf(usage)
	cost := stepCostUSD(settings.model, usage)
	var modelRef *contract.ModelRef
	if settings.model != "" || settings.providerID != "" {
		ref := contract.ModelRef{
			ID:         catalogModelID(settings.providerID, settings.model),
			ProviderID: contract.ProviderID(settings.providerID),
		}
		modelRef = &ref
	}

	backgroundWork := renderBackgroundWork(settings.jobs, sessionID)

	if err := session.Append(db, sessionID, session.Entry{
		ID:   id,
		Type: "compaction",
		Data: compactionData{
			Summary:          summary,
			FirstKeptEntryID: firstKept,
			TokensBefore:     tokensBefore,
			Model:            modelRef,
			Tokens:           tokens,
			Cost:             cost,
			Status:           "completed",
			Reason:           reason,
			ReadFiles:        files.Read,
			ModifiedFiles:    files.Modified,
			BackgroundWork:   backgroundWork,
		},
	}); err != nil {
		return agent.Result{}, err
	}
	recordSessionUsage(db, sessionID, settings.model, usage)

	ended := map[string]any{
		"sessionID": sessionID,
		"reason":    reason,
		"text":      summary,
		"tokens":    tokens,
		"cost":      cost,
	}
	if modelRef != nil {
		ended["model"] = *modelRef
	}
	contract.PublishTypedEvent("session.compaction.ended", ended)
	return agent.Result{
		EntryID:          id,
		Summary:          summary,
		FirstKeptEntryID: firstKept,
		TokensBefore:     tokensBefore,
		Folded:           len(toFold),
	}, nil
}

// trimReplay bounds how much history a turn replays.
//
// The cut moves forward to a user message, so a tool call never loses the
// results that answer it. A limit of zero leaves the replay alone.
func trimReplay(messages []piagent.AgentMessage, limit int) []piagent.AgentMessage {
	if limit <= 0 || len(messages) <= limit {
		return messages
	}

	cut := 0
	for index := len(messages) - limit; index < len(messages); index++ {
		if index < 0 {
			continue
		}
		if agent.IsValidCut(messages[index]) && messages[index].Role() == "user" {
			cut = index
			break
		}
	}
	if cut <= 0 {
		// No user message in the window: leave it whole rather than split a
		// tool call from its result.
		return messages
	}

	return messages[cut:]
}

// evictionOptions is the projection policy for one request.
func evictionOptions() agent.EvictOptions {
	return agent.EvictOptions{
		KeepRecent: agent.DefaultEvictKeepRecent,
		MinBytes:   agent.DefaultEvictMinBytes,
	}
}

// summarizerFor builds the provider a fold runs on.
//
// It resolves the same row a turn runs on, so a session that switched models
// summarizes with the model it is actually talking to.
func (d Deps) summarizerFor(db *gorm.DB, row model.SessionModel) (llm.Provider, string, string, error) {
	providers, err := provider.List(db)
	if err != nil {
		return nil, "", "", err
	}

	providerRow, modelID, err := pickProviderModel(providers, row.Model)
	if err != nil {
		return nil, "", "", humaBadRequest(err.Error())
	}
	if providerRow.Type == "acp" {
		return nil, "", "", humaBadRequest("ACP 代理模型仅支持会话内对话，上下文由代理自行管理，不支持外部压缩摘要或评估；请改用其他类型模型")
	}

	settings, _ := agentConfig().ModelSettingsFor(modelReference(providerRow, modelID))
	settings = applySessionVariant(settings, row.Model)

	summarizer, err := llm.NewProvider(withSessionIdentity(providerInputFromRow(providerRow, modelID, settings), &row))
	if err != nil {
		return nil, "", "", err
	}

	return summarizer, providerRow.ID, modelID, nil
}

// sessionContextWindow resolves the effective context window for a session's
// current model so manual compaction scales its budgets accurately.
func sessionContextWindow(db *gorm.DB, row model.SessionModel) int {
	providers, err := provider.List(db)
	if err != nil {
		return 0
	}
	providerRow, modelID, err := pickProviderModel(providers, row.Model)
	if err != nil {
		return 0
	}
	settings, _ := agentConfig().ModelSettingsFor(modelReference(providerRow, modelID))
	settings = applySessionVariant(settings, row.Model)
	window, _ := effectiveWindow(settings, providerRow, modelID)
	return window
}

// reportedWindow reads the context window a provider's cached listing reports
// for one model.
func reportedWindow(row model.ProviderModel, modelID string) int {
	if strings.TrimSpace(row.Models) == "" {
		return 0
	}

	var entries []map[string]any
	if json.Unmarshal([]byte(row.Models), &entries) != nil {
		return 0
	}
	for _, entry := range entries {
		if id, ok := entry["id"].(string); !ok || id != modelID {
			continue
		}
		for _, key := range []string{"context_window", "contextWindow"} {
			if value, ok := entry[key].(float64); ok && value > 0 {
				return int(value)
			}
		}
	}

	return 0
}

// autoCompact folds the conversation when it is close to the model's window.
//
// It runs between turns, which is where the context has just grown by a whole
// assistant response and its tool results. A fold that cannot run is not a turn
// error: the run continues either way, which is why every failure path returns
// no update rather than an error.
func autoCompact(
	ctx context.Context,
	db *gorm.DB,
	sessionID string,
	summarizer llm.Provider,
	providerID string,
	modelName string,
	window, reserve, threshold, keepRecent int,
	turn piagent.AgentTurnContext,
) (*piagent.AgentLoopTurnUpdate, error) {
	return autoCompactWithExtras(ctx, db, sessionID, summarizer, providerID, modelName, window, reserve, threshold, keepRecent, turn, nil, nil)
}

func autoCompactWithExtras(
	ctx context.Context,
	db *gorm.DB,
	sessionID string,
	summarizer llm.Provider,
	providerID string,
	modelName string,
	window, reserve, threshold, keepRecent int,
	turn piagent.AgentTurnContext,
	jobsMgr *jobs.Manager,
	spec *speculativeCompactor,
) (*piagent.AgentLoopTurnUpdate, error) {
	if summarizer == nil || window <= 0 {
		return nil, nil
	}
	currentTokens := agent.ContextTokens(turn.Context.Messages)
	if !agent.ShouldCompact(currentTokens, window, reserve, threshold) {
		if spec != nil {
			spec.MaybeWarm(ctx, db, sessionID, summarizer, window, reserve, threshold, keepRecent, currentTokens)
		}
		return nil, nil
	}

	fold, err := runCompaction(ctx, db, sessionID, summarizer, compactionSettings{
		keepRecentTokens: keepRecent,
		contextWindow:    window,
		model:            modelName,
		providerID:       providerID,
		jobs:             jobsMgr,
		speculative:      spec,
	})
	if errors.Is(err, errNothingToCompact) {
		// Context is already past the compaction threshold, yet FindCut found no
		// boundary within keepRecent (for example, the newest tool-call step alone
		// is larger than keepRecent). Force a retain-none fold instead of leaving
		// the next request to crash with context overflow.
		fold, err = runCompaction(ctx, db, sessionID, summarizer, compactionSettings{
			keepRecentTokens: keepRecent,
			contextWindow:    window,
			force:            true,
			model:            modelName,
			providerID:       providerID,
			jobs:             jobsMgr,
			speculative:      spec,
		})
	}
	if err != nil {
		return nil, nil //nolint:nilerr // a fold that cannot run never fails the turn
	}
	// No entry means no fold: a PreCompact hook refused it, or there was no whole
	// turn to remove. Rebuilding the context would then hand the loop the same
	// messages it already had, which is wasted work and a needless cache miss.
	if fold.EntryID == "" {
		return nil, nil
	}

	messages, err := replayMessages(db, sessionID)
	if err != nil {
		return nil, nil //nolint:nilerr // a fold that cannot run never fails the turn
	}
	messages = preserveLeadingSystemPrompt(turn.Context.Messages, messages)

	return &piagent.AgentLoopTurnUpdate{
		Context: &piagent.AgentContext{Messages: messages, Tools: turn.Context.Tools},
	}, nil
}

// preserveLeadingSystemPrompt keeps the live turn's base system prompt at
// index 0 when compaction or overflow recovery rebuilds messages from SQLite,
// since the base system prompt is injected at run start and never persisted.
func preserveLeadingSystemPrompt(existing, replayed []piagent.AgentMessage) []piagent.AgentMessage {
	if len(existing) == 0 {
		return replayed
	}
	sys, ok := existing[0].(piagent.SystemMessage)
	if !ok || strings.TrimSpace(sys.Content) == "" {
		return replayed
	}
	out := make([]piagent.AgentMessage, 0, len(replayed)+1)
	out = append(out, sys)
	out = append(out, replayed...)
	return out
}

// compactBeforePrompt folds the conversation when the window is already close to
// full before a new request is built.
//
// A plain answer with no tool call ends a run without ever reaching
// PrepareNextTurn, so the check between steps is not enough: a conversation of
// ordinary questions would grow past the window without a fold ever being due at
// a point where the loop looks. This is the other half of the automatic trigger.
//
// A fold that cannot run leaves the turn alone: the request is built from
// whatever history there is.
func compactBeforePrompt(
	ctx context.Context,
	db *gorm.DB,
	sessionID string,
	summarizer llm.Provider,
	providerID string,
	modelName string,
	window, reserve, threshold, keepRecent int,
	extraTokens ...int,
) bool {
	return compactBeforePromptExcluding(ctx, db, sessionID, summarizer, providerID, modelName, window, reserve, threshold, keepRecent, nil, "", extraTokens...)
}

func compactBeforePromptExcluding(
	ctx context.Context,
	db *gorm.DB,
	sessionID string,
	summarizer llm.Provider,
	providerID string,
	modelName string,
	window, reserve, threshold, keepRecent int,
	excludeIDs map[string]bool,
	firstPendingID string,
	extraTokens ...int,
) bool {
	return compactBeforePromptExcludingWithJobs(ctx, db, sessionID, summarizer, providerID, modelName, window, reserve, threshold, keepRecent, excludeIDs, firstPendingID, nil, extraTokens...)
}

func compactBeforePromptExcludingWithJobs(
	ctx context.Context,
	db *gorm.DB,
	sessionID string,
	summarizer llm.Provider,
	providerID string,
	modelName string,
	window, reserve, threshold, keepRecent int,
	excludeIDs map[string]bool,
	firstPendingID string,
	jobsMgr *jobs.Manager,
	extraTokens ...int,
) bool {
	if summarizer == nil || window <= 0 {
		return false
	}

	messages, err := replayMessagesExcluding(db, sessionID, excludeIDs)
	if err != nil {
		return false
	}
	extra := 0
	for _, n := range extraTokens {
		if n > 0 {
			extra += n
		}
	}
	if !agent.ShouldCompact(agent.ContextTokens(messages)+extra, window, reserve, threshold) {
		return false
	}

	res, err := runCompaction(ctx, db, sessionID, summarizer, compactionSettings{
		keepRecentTokens: keepRecent,
		contextWindow:    window,
		model:            modelName,
		providerID:       providerID,
		excludeIDs:       excludeIDs,
		firstPendingID:   firstPendingID,
		jobs:             jobsMgr,
	})
	if errors.Is(err, errNothingToCompact) {
		res, err = runCompaction(ctx, db, sessionID, summarizer, compactionSettings{
			keepRecentTokens: keepRecent,
			contextWindow:    window,
			force:            true,
			model:            modelName,
			providerID:       providerID,
			excludeIDs:       excludeIDs,
			firstPendingID:   firstPendingID,
			jobs:             jobsMgr,
		})
	}
	return err == nil && res.EntryID != ""
}

type speculativeResult struct {
	lastFoldedID string
	prevSummary  string
	summary      string
	response     *llm.Response
}

// speculativeCompactor pre-warms a compaction summary asynchronously once the
// conversation enters the pre-compaction zone (e.g. 72% of context window) so
// hitting the hard 80% compaction threshold commits immediately with zero wait.
type speculativeCompactor struct {
	mu       sync.Mutex
	inFlight bool
	lastCut  string
	ready    *speculativeResult
}

func newSpeculativeCompactor() *speculativeCompactor {
	return &speculativeCompactor{}
}

// MaybeWarm kicks off at most one background summarization pass when the
// context is approaching the compaction threshold.
func (s *speculativeCompactor) MaybeWarm(
	ctx context.Context,
	db *gorm.DB,
	sessionID string,
	summarizer llm.Provider,
	contextWindow, reserve, threshold, keepRecent int,
	currentTokens int,
) {
	if s == nil || summarizer == nil || contextWindow <= 0 {
		return
	}
	warmThreshold := threshold - 8
	if warmThreshold < 50 {
		warmThreshold = 50
	}
	if !agent.ShouldCompact(currentTokens, contextWindow, reserve, warmThreshold) {
		return
	}
	// If already at hard threshold, let synchronous autoCompact handle it.
	if agent.ShouldCompact(currentTokens, contextWindow, reserve, threshold) {
		return
	}

	items, previous, err := replayItems(db, sessionID)
	if err != nil || len(items) == 0 {
		return
	}
	effKeep := agent.EffectiveKeepRecentTokens(contextWindow, keepRecent)
	cut, ok := agent.FindCut(items, effKeep)
	if !ok || cut <= 0 || cut > len(items) {
		return
	}
	toFold := items[:cut]
	lastID := toFold[len(toFold)-1].EntryID

	s.mu.Lock()
	if s.inFlight || s.lastCut == lastID || (s.ready != nil && s.ready.lastFoldedID == lastID) {
		s.mu.Unlock()
		return
	}
	s.inFlight = true
	s.lastCut = lastID
	s.mu.Unlock()

	templates, tErr := readTemplates(db)
	if tErr != nil {
		s.mu.Lock()
		s.inFlight = false
		s.mu.Unlock()
		return
	}

	go func() {
		defer func() {
			s.mu.Lock()
			s.inFlight = false
			s.mu.Unlock()
		}()
		key := "summary"
		if previous.Summary != "" {
			key = "summary-update"
		}
		msgs := agent.SummaryRequestWithBudget(toFold, previous.Summary, contextWindow)
		msgs[0].Content = prompts.Source(key, templates.Overrides)
		resp, callErr := summarizer.Complete(ctx, msgs, nil)
		if callErr != nil || resp == nil {
			return
		}
		text := strings.TrimSpace(resp.Content)
		if text == "" {
			return
		}
		s.mu.Lock()
		s.ready = &speculativeResult{
			lastFoldedID: lastID,
			prevSummary:  previous.Summary,
			summary:      text,
			response:     resp,
		}
		s.mu.Unlock()
	}()
}

// Take returns and clears a pre-warmed summary if its folded prefix matches.
func (s *speculativeCompactor) Take(lastFoldedID, prevSummary string) (speculativeResult, bool) {
	if s == nil {
		return speculativeResult{}, false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.ready == nil {
		return speculativeResult{}, false
	}
	if s.ready.lastFoldedID != lastFoldedID || s.ready.prevSummary != prevSummary {
		return speculativeResult{}, false
	}
	res := *s.ready
	s.ready = nil
	return res, true
}
