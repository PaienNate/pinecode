package contractimpl

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"strings"
	"sync"
	"time"
	"unicode"

	"gorm.io/gorm"

	piagent "github.com/PaienNate/pineagent"

	"auth/api/contract"
	"auth/internal/core/agent"
	"auth/internal/core/judge"
	"auth/internal/core/prewalk"
	"auth/internal/host/agentconfig"
	"auth/internal/llm"
	"auth/internal/llm/models"
	"auth/internal/llm/statistics"
	"auth/model"
	"auth/service/provider"
	"auth/service/session"
)

// prewalkModelSpec captures a model reference together with its explicit
// thinking/variant level for hand-off restoration and noop checks.
type prewalkModelSpec struct {
	Model    piagent.ModelRef
	Thinking string
}

// prewalkHandoffRecord records the last completed hand-off (or an escalate move
// to the planner) so the next auto task or /new can return to RestoreTo unless
// a manual selection took ownership.
type prewalkHandoffRecord struct {
	Target        piagent.ModelRef
	TargetVariant string
	Auto          bool
	RestoreTo     prewalkModelSpec
	Escalated     bool
}

// prewalkSessionState holds per-session prewalk lifecycle state across turns.
type prewalkSessionState struct {
	mu              sync.Mutex
	manualArm       *prewalk.Arm
	autoSuppressed  bool
	startupDisabled bool
	handoff         *prewalkHandoffRecord
	warned          map[string]bool
}

func (s *prewalkSessionState) warnOnce(message string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.warned == nil {
		s.warned = make(map[string]bool)
	}
	if s.warned[message] {
		return
	}
	s.warned[message] = true
	log.Print(message)
}

func publishPrewalkArmed(sessionID string, arm prewalk.Arm) {
	payload := map[string]any{
		"sessionID": sessionID,
		"target": contract.ModelRef{
			ID:         prewalkCatalogModelID(arm.Target),
			ProviderID: contract.ProviderID(arm.Target.Provider),
			Variant:    variantPtr(arm.Thinking),
		},
		"auto": arm.Auto,
	}
	if arm.Source != "" {
		payload["source"] = arm.Source
	}
	contract.PublishTypedEvent("session.prewalk.armed", payload)
}

func publishPrewalkDisarmed(sessionID string, arm prewalk.Arm, reason string) {
	payload := map[string]any{
		"sessionID": sessionID,
		"reason":    reason,
	}
	if arm.Target.ID != "" {
		payload["target"] = contract.ModelRef{
			ID:         prewalkCatalogModelID(arm.Target),
			ProviderID: contract.ProviderID(arm.Target.Provider),
			Variant:    variantPtr(arm.Thinking),
		}
	}
	contract.PublishTypedEvent("session.prewalk.disarmed", payload)
}

// prewalkEntryType marks the log entry a hand-off leaves behind.
//
// It is not a "message", so the replay ignores it: it is state about the log,
// not something the model reads. What reads it is the next prompt, which must
// not arm a second hand-off for a session that already spent its one.
const prewalkEntryType = "prewalk"

// prewalkSpent reports whether the active branch of this session already spent
// a non-auto hand-off. Walking the active branch keeps rewinding/branching
// before a handoff consistent.
func prewalkSpent(db *gorm.DB, sessionID string) bool {
	entries, err := session.ListEntries(db, sessionID, "asc", 0)
	if err != nil {
		return false
	}
	for _, entry := range entries {
		if entry.Type != prewalkEntryType {
			continue
		}
		var payload struct {
			Auto bool `json:"auto"`
		}
		if err := json.Unmarshal([]byte(entry.Data), &payload); err == nil && payload.Auto {
			continue
		}
		return true
	}
	return false
}

// parsePrewalkSelector splits an optional `#variant` or `:thinking` suffix
// from a model selector.
func parsePrewalkSelector(ref string) (string, string) {
	ref = strings.TrimSpace(ref)
	if base, suffix, ok := strings.Cut(ref, "#"); ok {
		return strings.TrimSpace(base), strings.TrimSpace(suffix)
	}
	if idx := strings.LastIndexByte(ref, ':'); idx > 0 {
		candidate := strings.ToLower(strings.TrimSpace(ref[idx+1:]))
		switch candidate {
		case "off", "none", "inherit", "minimal", "low", "medium", "high", "xhigh", "max":
			return strings.TrimSpace(ref[:idx]), candidate
		}
	}
	return ref, ""
}

// resolvePrewalkTarget turns the configured target (or comma-separated fallback
// list) into the reference a hand-off moves to.
//
// Each candidate is a models[].model entry, optionally carrying `#variant` or
// `:level`, and disabled providers are skipped so fallback candidates degrade
// gracefully instead of aborting startup.
func resolvePrewalkTarget(providers []model.ProviderModel, ref string) (piagent.ModelRef, string, error) {
	candidates := strings.Split(ref, ",")
	var lastErr error
	for _, raw := range candidates {
		candidate := strings.TrimSpace(raw)
		if candidate == "" {
			continue
		}
		base, explicitThinking := parsePrewalkSelector(candidate)
		row, apiModel, err := resolveTeamModel(providers, base)
		if err != nil {
			lastErr = err
			continue
		}
		if !row.Enabled {
			lastErr = fmt.Errorf("model %q: provider %q is disabled", base, row.Name)
			continue
		}
		thinking := prewalk.NormalizeThinking(explicitThinking)
		if explicitThinking == "" {
			settings, _ := agentConfig().ModelSettingsFor(modelReference(row, apiModel))
			thinking = prewalk.NormalizeThinking(settings.ReasoningDefault)
		}
		return piagent.ModelRef{
			ID:       apiModel,
			Provider: row.ID,
			API:      row.Type,
			BaseURL:  row.BaseURL,
		}, thinking, nil
	}
	if lastErr != nil {
		return piagent.ModelRef{}, "", lastErr
	}
	return piagent.ModelRef{}, "", errors.New("prewalk target is empty")
}

// prewalkTargetWarning says why a target is a poor choice, or "" when it is fine.
//
// The reference implementation has no price or window awareness at all: its
// target is a role alias, and "cheaper" is whatever the reader declared. Here
// the catalog is in hand, so the two ways a hand-off goes wrong are named
// instead of discovered later. Neither refuses the hand-off: a reader may
// deliberately move to a stronger model to finish.
func prewalkTargetWarning(fromRow model.ProviderModel, fromModel string, providers []model.ProviderModel, targetRef string) string {
	toRef, _, err := resolvePrewalkTarget(providers, targetRef)
	if err != nil {
		return ""
	}
	toRow, ok := providerByID(providers, toRef.Provider)
	if !ok {
		return ""
	}
	toModel := toRef.ID

	fromSettings, _ := agentConfig().ModelSettingsFor(modelReference(fromRow, fromModel))
	toSettings, _ := agentConfig().ModelSettingsFor(modelReference(toRow, toModel))

	fromWindow, _ := effectiveWindow(fromSettings, fromRow, fromModel)
	toWindow, _ := effectiveWindow(toSettings, toRow, toModel)
	if toWindow > 0 && fromWindow > 0 && toWindow < fromWindow {
		return fmt.Sprintf("target window %d is smaller than the session's %d; the hand-off folds sooner", toWindow, fromWindow)
	}

	fromPrice, fromPriced := modelPrice(fromModel)
	toPrice, toPriced := modelPrice(toModel)
	if fromPriced && toPriced && toPrice > fromPrice {
		return fmt.Sprintf("target costs $%g/M against the session's $%g/M; this hand-off goes up-market", toPrice, fromPrice)
	}

	return ""
}

func prewalkCatalogModelID(ref piagent.ModelRef) string {
	if ref.Provider != "" && !strings.HasPrefix(ref.ID, ref.Provider+"/") {
		return ref.Provider + "/" + ref.ID
	}
	return ref.ID
}

func recordPrewalkHandoffArm(db *gorm.DB, sessionID string, arm prewalk.Arm, entries ...session.Entry) error {
	return recordPrewalkHandoffArmWith(db, sessionID, arm, nil, entries...)
}

// recordPrewalkHandoffArmWith is recordPrewalkHandoffArm with extra session
// columns written in the same transaction (used by plan-yolo to also leave the
// Plan agent).
func recordPrewalkHandoffArmWith(db *gorm.DB, sessionID string, arm prewalk.Arm, extra map[string]any, entries ...session.Entry) error {
	modelRef := contract.ModelRef{
		ID:         prewalkCatalogModelID(arm.Target),
		ProviderID: contract.ProviderID(arm.Target.Provider),
		Variant:    variantPtr(arm.Thinking),
	}
	encoded, err := json.Marshal(modelRef)
	if err != nil {
		return err
	}
	entryData := map[string]any{
		"modelID":    arm.Target.ID,
		"providerID": arm.Target.Provider,
	}
	if arm.Thinking != "" {
		entryData["variant"] = arm.Thinking
	}
	if arm.Auto {
		entryData["auto"] = true
	}
	// The team is cleared for the same reason a manual switch clears it: the
	// session's seat is no longer the one the team resolved.
	updates := map[string]any{"model": string(encoded), "team": ""}
	for key, value := range extra {
		updates[key] = value
	}
	if err := db.Transaction(func(tx *gorm.DB) error {
		if err := session.Append(tx, sessionID, append(entries, session.Entry{
			ID:   newMessageID(),
			Type: prewalkEntryType,
			Data: entryData,
		})...); err != nil {
			return err
		}
		return tx.Model(&model.SessionModel{}).Where("id = ?", sessionID).
			Updates(updates).Error
	}); err != nil {
		return err
	}

	if agent, ok := extra["agent"].(string); ok && agent != "" {
		contract.PublishTypedEvent("session.agent.selected", map[string]any{
			"sessionID": sessionID,
			"agent":     agent,
		})
	}
	contract.PublishTypedEvent("session.model.selected", map[string]any{
		"sessionID": sessionID,
		"model":     modelRef,
		"prewalk":   true,
	})
	return nil
}

func persistSessionPrewalkModel(db *gorm.DB, sessionID string, spec prewalkModelSpec, extra map[string]any) (string, error) {
	modelRef := contract.ModelRef{
		ID:         prewalkCatalogModelID(spec.Model),
		ProviderID: contract.ProviderID(spec.Model.Provider),
		Variant:    variantPtr(spec.Thinking),
	}
	encoded, err := json.Marshal(modelRef)
	if err != nil {
		return "", err
	}
	if err := db.Model(&model.SessionModel{}).Where("id = ?", sessionID).
		Updates(map[string]any{"model": string(encoded), "team": ""}).Error; err != nil {
		return "", err
	}
	payload := map[string]any{
		"sessionID": sessionID,
		"model":     modelRef,
		"prewalk":   true,
	}
	for k, v := range extra {
		payload[k] = v
	}
	contract.PublishTypedEvent("session.model.selected", payload)
	return string(encoded), nil
}

// modelPrice is a model's input price per million tokens, and whether the
// catalog knows it.
func modelPrice(modelID string) (float64, bool) {
	price, ok := models.LookupPrice(modelID)
	if !ok || price.Input <= 0 {
		return 0, false
	}
	return price.Input, true
}

// prewalkToolNames names the tools a loadout offers, which is how the
// coordinator decides whether a session can act at all.
func prewalkToolNames(loadout []piagent.AgentTool) []string {
	names := make([]string, 0, len(loadout))
	for _, tool := range loadout {
		names = append(names, tool.Name())
	}
	return names
}

// injectPrewalkSteering appends the hand-off's steering to a request.
//
// It is a projection and never stored: the plan nudge belongs to the turn that
// is still planning, and a replayed transcript that carried it would read as
// something the reader had said.
func injectPrewalkSteering(messages []piagent.AgentMessage, handoff *prewalk.Coordinator) []piagent.AgentMessage {
	if handoff == nil {
		return messages
	}

	body, ok := handoff.Nudge()
	if !ok {
		body, ok = handoff.Checklist()
	}
	if !ok {
		return messages
	}

	// Emit as an ephemeral user message rather than a system message so
	// providers do not hoist it into the top-level system prompt and bust the
	// prompt cache prefix.
	return append(messages, piagent.UserMessage{
		Content:   piagent.UserText(agent.WrapSystemReminder(body)),
		Ephemeral: true,
	})
}

// takePrewalkUpdate turns a fired hand-off into the loop update that applies it,
// and clears the slot so it is applied exactly once.
func takePrewalkUpdate(pending **prewalk.Arm) *piagent.AgentLoopTurnUpdate {
	arm := *pending
	if arm == nil {
		return nil
	}
	*pending = nil

	target := arm.Target
	update := &piagent.AgentLoopTurnUpdate{Model: &target}
	if arm.Thinking != "" {
		level := arm.Thinking
		update.ThinkingLevel = &level
	}
	return update
}

// applyPrewalkHandoff persists a fired hand-off before exposing it to the loop.
// A failed write must leave both the resolver and pending state untouched.
func applyPrewalkHandoff(arm prewalk.Arm, persist func() error, setCurrent func(piagent.ModelRef), pending **prewalk.Arm) error {
	if err := persist(); err != nil {
		return err
	}
	setCurrent(arm.Target)
	fired := arm
	*pending = &fired
	return nil
}

// mergeTurnUpdates folds a hand-off into whatever the fold path decided. Both
// hooks steer the next turn, and neither may overwrite the other: the fold
// carries the shortened context, the hand-off carries the model.
func mergeTurnUpdates(handoff, compacted *piagent.AgentLoopTurnUpdate) *piagent.AgentLoopTurnUpdate {
	switch {
	case handoff == nil:
		return compacted
	case compacted == nil:
		return handoff
	}

	if compacted.Context != nil {
		if handoff.Context != nil && (len(handoff.Context.Tools) > 0 || len(handoff.Context.Messages) > 0) {
			mergedCtx := *compacted.Context
			if len(handoff.Context.Tools) > 0 {
				mergedCtx.Tools = handoff.Context.Tools
			}
			// Preserve a refreshed leading system prompt (e.g. after exiting
			// plan mode and restoring the full tool catalog) over the stale
			// prompt preserved by autoCompact.
			if len(handoff.Context.Messages) > 0 && len(mergedCtx.Messages) > 0 {
				if sys, ok := handoff.Context.Messages[0].(piagent.SystemMessage); ok && strings.TrimSpace(sys.Content) != "" {
					if _, targetHasSys := mergedCtx.Messages[0].(piagent.SystemMessage); targetHasSys {
						msgsCopy := append([]piagent.AgentMessage(nil), mergedCtx.Messages...)
						msgsCopy[0] = sys
						mergedCtx.Messages = msgsCopy
					}
				}
			}
			handoff.Context = &mergedCtx
		} else {
			handoff.Context = compacted.Context
		}
	}
	handoff.Messages = append(handoff.Messages, compacted.Messages...)
	return handoff
}

// classifyTaskWithContext asks the judge whether this task is worth a hand-off.
//
// It fails open in every direction: no client, a judge error, a timeout or an
// answer that does not parse all leave the session exactly as it was. The
// feature is an optimization, and a turn must not wait on it to be correct.
func classifyTaskWithContext(
	ctx context.Context,
	statsStore *statistics.Store,
	sessionID, projectID string,
	prewalkConfig agentconfig.Prewalk,
	timeoutOverride time.Duration,
	initial []piagent.AgentMessage,
	replayed []piagent.AgentMessage,
) (prewalk.Decision, bool) {
	if strings.TrimSpace(prewalkConfig.JudgeURL) == "" {
		return prewalk.Decision{}, false
	}

	timeout := time.Duration(prewalkConfig.JudgeTimeout) * time.Second
	if timeoutOverride > 0 {
		timeout = timeoutOverride
	}
	client, err := judge.New(judge.Config{
		BaseURL: prewalkConfig.JudgeURL,
		APIKey:  prewalkConfig.JudgeKey,
		Model:   prewalkConfig.JudgeModel,
		Timeout: timeout,
	})
	if err != nil {
		log.Printf("prewalk judge: %v", err)
		return prewalk.Decision{}, false
	}

	request := ""
	for _, message := range initial {
		if user, ok := message.(piagent.UserMessage); ok {
			if text := userText(user); text != "" {
				request = text
				break
			}
		}
	}
	if request == "" {
		return prewalk.Decision{}, false
	}

	prevRequest, lastReply := extractFollowUpContext(replayed)

	judgeCtx, rec := statistics.Begin(ctx, statsStore, statistics.Event{
		Session:  sessionID,
		Project:  projectID,
		Provider: "judge",
		Model:    prewalkConfig.JudgeModel,
		Source:   "prewalk-judge",
		Requests: 1,
	}, func(err error) { log.Printf("record prewalk-judge statistics: %v", err) })
	defer rec.Finish()

	probability, usage, err := client.ProbabilityWithUsage(judgeCtx, prewalk.State(request, prevRequest, lastReply), prewalk.Instructions(), nil)
	if err != nil {
		log.Printf("prewalk judge: %v", err)
		return prewalk.Decision{}, false
	}
	var inPtr, outPtr *int64
	if usage.InputTokens > 0 || usage.OutputTokens > 0 {
		inVal, outVal := usage.InputTokens, usage.OutputTokens
		inPtr, outPtr = &inVal, &outVal
	}
	statistics.RecordCall(judgeCtx, "judge", prewalkConfig.JudgeModel, "", inPtr, outPtr, nil)
	return prewalk.Classify(probability, prewalkConfig.Threshold), true
}

func extractFollowUpContext(replayed []piagent.AgentMessage) (prevRequest, lastReply string) {
	for i := len(replayed) - 1; i >= 0; i-- {
		switch msg := replayed[i].(type) {
		case piagent.AssistantMessage:
			if lastReply == "" {
				var b strings.Builder
				for _, block := range msg.Content {
					if text, ok := block.(piagent.TextContent); ok {
						b.WriteString(text.Text)
					}
				}
				lastReply = strings.TrimSpace(b.String())
			}
		case piagent.UserMessage:
			if prevRequest == "" {
				prevRequest = userText(msg)
			}
		}
		if prevRequest != "" && lastReply != "" {
			break
		}
	}
	return prevRequest, lastReply
}

// beginAutoTask runs at the start of a new user prompt. An automatic hand-off
// belongs to the task that armed it: the next task returns to RestoreTo unless
// a manual selection replaced it.
func (d Deps) beginAutoTask(db *gorm.DB, row *model.SessionModel, providers []model.ProviderModel) {
	state := d.Runs.prewalkState(row.ID)
	state.mu.Lock()
	handoff := state.handoff
	if handoff == nil || !handoff.Auto {
		state.mu.Unlock()
		return
	}
	state.handoff = nil
	state.mu.Unlock()

	if !sessionMatchesPrewalkSpec(providers, row.Model, prewalkModelSpec{Model: handoff.Target, Thinking: handoff.TargetVariant}) {
		return
	}
	if !providerEnabled(providers, handoff.RestoreTo.Model.Provider) {
		log.Printf("prewalk: could not restore %s/%s: provider unavailable", handoff.RestoreTo.Model.Provider, handoff.RestoreTo.Model.ID)
		return
	}
	encoded, err := persistSessionPrewalkModel(db, row.ID, handoff.RestoreTo, map[string]any{"restored": true})
	if err != nil {
		log.Printf("prewalk: restore model failed: %v", err)
		return
	}
	row.Model = encoded
}

// resetPrewalkForNewSession retires the outgoing cycle, clears session-local
// opt-outs (--no-prewalk / /prewalk off), restores the planning model if a
// handoff was still active and unreplaced, and prepares configured prewalk for
// the fresh cycle.
func (d Deps) resetPrewalkForNewSession(db *gorm.DB, sessionID string) error {
	row, err := d.sessionAt(db, sessionID)
	if err != nil {
		return err
	}
	providers, err := provider.List(db)
	if err != nil {
		return err
	}
	cfg := agentConfig().Prewalk.Defaults()
	state := d.Runs.prewalkState(sessionID)

	state.mu.Lock()
	handoff := state.handoff
	droppedManual := state.manualArm
	state.manualArm = nil
	state.autoSuppressed = false
	state.startupDisabled = false
	state.handoff = nil
	state.warned = make(map[string]bool)
	state.mu.Unlock()

	if droppedManual != nil {
		publishPrewalkDisarmed(sessionID, *droppedManual, "new_session")
	}
	if run := d.Runs.active(sessionID); run != nil {
		run.handoffMu.Lock()
		var liveArm prewalk.Arm
		var hadLive bool
		if run.prewalk != nil {
			if arm, ok := run.prewalk.Arm(); ok {
				liveArm = arm
				hadLive = true
			}
			run.prewalk.Disarm()
		}
		run.handoffMu.Unlock()
		if hadLive {
			publishPrewalkDisarmed(sessionID, liveArm, "new_session")
		}
	}

	if handoff != nil && (cfg.Enabled || handoff.Auto) &&
		sessionMatchesPrewalkSpec(providers, row.Model, prewalkModelSpec{Model: handoff.Target, Thinking: handoff.TargetVariant}) {
		if !providerEnabled(providers, handoff.RestoreTo.Model.Provider) {
			log.Printf("prewalk: could not restore %s/%s on /new: provider unavailable", handoff.RestoreTo.Model.Provider, handoff.RestoreTo.Model.ID)
		} else if encoded, err := persistSessionPrewalkModel(db, sessionID, handoff.RestoreTo, map[string]any{"restored": true}); err != nil {
			log.Printf("prewalk: restore on /new failed: %v", err)
		} else {
			row.Model = encoded
		}
	}

	if !cfg.Arms() {
		return nil
	}
	target, level, err := resolvePrewalkTarget(providers, cfg.Into)
	if err != nil {
		log.Printf("prewalk: /new target unavailable: %v", err)
		return nil
	}
	curProvider, curModelID, err := pickProviderModel(providers, row.Model)
	if err == nil {
		curRef := piagent.ModelRef{ID: curModelID, Provider: curProvider.ID, API: curProvider.Type, BaseURL: curProvider.BaseURL}
		curSettings, _ := agentConfig().ModelSettingsFor(modelReference(curProvider, curModelID))
		curSettings = applySessionVariant(curSettings, row.Model)
		curThinking := prewalk.NormalizeThinking(curSettings.ReasoningDefault)
		if prewalk.WouldBeNoop(curRef, curThinking, target, level) {
			publishPrewalkDisarmed(sessionID, prewalk.Arm{Target: target, Thinking: level, Source: "configured"}, "noop")
			return nil
		}
	}
	arm := prewalk.Arm{Target: target, Thinking: level, Source: "configured"}
	state.mu.Lock()
	state.manualArm = &arm
	state.mu.Unlock()
	publishPrewalkArmed(sessionID, arm)
	return nil
}

func sessionMatchesPrewalkSpec(providers []model.ProviderModel, sessionModel string, spec prewalkModelSpec) bool {
	row, modelID, err := pickProviderModel(providers, sessionModel)
	if err != nil {
		return false
	}
	if row.ID != spec.Model.Provider || modelID != spec.Model.ID {
		return false
	}
	currentVariant := sessionModelVariant(sessionModel)
	if currentVariant == "" {
		settings, _ := agentConfig().ModelSettingsFor(modelReference(row, modelID))
		currentVariant = prewalk.NormalizeThinking(settings.ReasoningDefault)
	}
	return prewalk.WouldBeNoop(
		piagent.ModelRef{ID: modelID, Provider: row.ID},
		currentVariant,
		spec.Model,
		spec.Thinking,
	)
}

func providerEnabled(providers []model.ProviderModel, providerID string) bool {
	for _, row := range providers {
		if row.ID == providerID {
			return row.Enabled
		}
	}
	return false
}

// prewalkPrefix matches `/prewalk` typed directly in the prompt box.
func prewalkPrefix(text string) (string, bool) {
	trimmed := strings.TrimSpace(text)
	if trimmed == "/prewalk" {
		return "", true
	}
	if strings.HasPrefix(trimmed, "/prewalk") {
		rest := trimmed[len("/prewalk"):]
		if len(rest) > 0 {
			r, _ := utf8FirstRune(rest)
			if unicode.IsSpace(r) {
				return strings.TrimSpace(rest), true
			}
		}
	}
	return "", false
}

func utf8FirstRune(s string) (rune, int) {
	for _, r := range s {
		return r, len(string(r))
	}
	return 0, 0
}

func cutFirstField(s string) (string, string) {
	s = strings.TrimSpace(s)
	if s == "" {
		return "", ""
	}
	idx := strings.IndexFunc(s, unicode.IsSpace)
	if idx < 0 {
		return s, ""
	}
	return s[:idx], strings.TrimSpace(s[idx:])
}

// looksLikePrewalkSelector reports whether token has the syntactic shape of a
// provider/model selector (or a comma-separated fallback list of selectors).
// It rejects filesystem paths (/..., ./..., ../..., ~/...) and URLs (://).
func looksLikePrewalkSelector(token string) bool {
	token = strings.TrimSpace(token)
	if token == "" {
		return false
	}
	parts := strings.Split(token, ",")
	seen := 0
	for _, raw := range parts {
		candidate := strings.TrimSpace(raw)
		if candidate == "" {
			return false
		}
		if strings.HasPrefix(candidate, "/") ||
			strings.HasPrefix(candidate, "./") ||
			strings.HasPrefix(candidate, "../") ||
			strings.HasPrefix(candidate, "~/") ||
			strings.Contains(candidate, "://") {
			return false
		}
		base, _ := parsePrewalkSelector(candidate)
		providerName, apiModel := splitModelRef(base)
		if providerName == "" || apiModel == "" {
			return false
		}
		seen++
	}
	return seen > 0
}

// matchesPrewalkProvider reports whether token syntactically looks like a
// prewalk selector and at least one candidate names a configured provider ID or
// name. When trailing prompt text is present, this prevents relative file paths
// such as `api/contractimpl/prewalk.go explain this` from being mistaken for a
// model selector.
func matchesPrewalkProvider(providers []model.ProviderModel, token string) bool {
	if !looksLikePrewalkSelector(token) {
		return false
	}
	for _, raw := range strings.Split(token, ",") {
		base, _ := parsePrewalkSelector(strings.TrimSpace(raw))
		providerName, _ := splitModelRef(base)
		for _, row := range providers {
			if row.ID == providerName || row.Name == providerName {
				return true
			}
		}
	}
	return false
}

func consumePrewalkSelector(providers []model.ProviderModel, input string) (string, string, bool) {
	tok, rest := cutFirstField(input)
	if tok == "" {
		return "", "", false
	}
	if rest == "" {
		if looksLikePrewalkSelector(tok) {
			return tok, "", true
		}
		return "", strings.TrimSpace(input), false
	}
	if matchesPrewalkProvider(providers, tok) {
		return tok, rest, true
	}
	return "", strings.TrimSpace(input), false
}

const prewalkCommandUsage = "Usage: /prewalk [provider/model] [prompt] | /prewalk restart [from] [into] [prompt] | /prewalk off"

// prewalkCommand runs the action slash commands `/prewalk [into]`,
// `/prewalk restart [from] [into]`, and `/prewalk off`.
func (d Deps) prewalkCommand(db *gorm.DB, sessionID, rawArgs string) (string, error) {
	notice, _, err := d.prewalkCommandWithPrompt(db, sessionID, rawArgs)
	return notice, err
}

// prewalkCommandWithPrompt runs `/prewalk` and returns both the command notice
// and any trailing natural-language prompt to immediately submit in the same
// turn (e.g. `/prewalk 你能给我演示一下吗` or `/prewalk smol/mini 请演示`).
func (d Deps) prewalkCommandWithPrompt(db *gorm.DB, sessionID, rawArgs string) (string, string, error) {
	first, rest := cutFirstField(rawArgs)
	var verb string
	remaining := strings.TrimSpace(rawArgs)
	switch strings.ToLower(first) {
	case "restart", "off":
		verb = strings.ToLower(first)
		remaining = rest
	}

	if verb == "off" && remaining != "" {
		return "", "", humaBadRequest(prewalkCommandUsage)
	}

	state := d.Runs.prewalkState(sessionID)

	if verb == "off" {
		wasArmed := false
		var disarmedArm prewalk.Arm
		state.mu.Lock()
		state.autoSuppressed = true
		if state.manualArm != nil {
			wasArmed = true
			disarmedArm = *state.manualArm
			state.manualArm = nil
		}
		state.mu.Unlock()

		if run := d.Runs.active(sessionID); run != nil {
			run.handoffMu.Lock()
			if run.prewalk != nil {
				if arm, ok := run.prewalk.Arm(); ok {
					wasArmed = true
					disarmedArm = arm
				}
				run.prewalk.Disarm()
			}
			run.handoffMu.Unlock()
		}
		if wasArmed {
			publishPrewalkDisarmed(sessionID, disarmedArm, "command_off")
			return "Prewalk off: canceled this session's pending handoff; keeping the active model.", "", nil
		}
		return "Prewalk already off for this session; keeping the active model.", "", nil
	}

	row, err := d.sessionAt(db, sessionID)
	if err != nil {
		return "", "", err
	}
	providers, err := provider.List(db)
	if err != nil {
		return "", "", err
	}
	if curProv, _, pErr := pickProviderModel(providers, row.Model); pErr == nil && curProv.Type == "acp" {
		return "", "", humaBadRequest("Prewalk 模型交接仅适用于直连 API 模型；当前会话使用 ACP 代理，由代理自身管理工具循环与模型切换")
	}
	cfg := agentConfig().Prewalk.Defaults()

	var fromSelector string
	var intoSelector string
	var followUpPrompt string
	if verb == "restart" {
		fromSelector = cfg.From
		intoSelector = cfg.Into
		if sel, after, ok := consumePrewalkSelector(providers, remaining); ok {
			fromSelector = sel
			remaining = after
			if sel2, after2, ok2 := consumePrewalkSelector(providers, remaining); ok2 {
				intoSelector = sel2
				remaining = after2
			}
		}
		followUpPrompt = strings.TrimSpace(remaining)
	} else {
		intoSelector = cfg.Into
		if sel, after, ok := consumePrewalkSelector(providers, remaining); ok {
			intoSelector = sel
			remaining = after
		}
		followUpPrompt = strings.TrimSpace(remaining)
	}

	if strings.TrimSpace(intoSelector) == "" {
		return "", "", humaBadRequest("prewalk target model is not configured: set a hand-off target in Settings -> Model Handoff, or pass /prewalk <provider/model> [prompt]")
	}
	target, targetThinking, err := resolvePrewalkTarget(providers, intoSelector)
	if err != nil {
		return "", "", humaBadRequest(err.Error())
	}

	// Inspect any currently armed handoff (pending manualArm or active run coordinator).
	currentArm := func() (*prewalk.Arm, *sessionRun) {
		state.mu.Lock()
		var existing *prewalk.Arm
		if state.manualArm != nil {
			c := *state.manualArm
			existing = &c
		}
		state.mu.Unlock()
		run := d.Runs.active(sessionID)
		if existing == nil && run != nil {
			run.handoffMu.Lock()
			if run.prewalk != nil {
				if arm, ok := run.prewalk.Arm(); ok {
					existing = &arm
				}
			}
			run.handoffMu.Unlock()
		}
		return existing, run
	}

	if verb != "restart" {
		if existing, run := currentArm(); existing != nil {
			if existing.Target.ID == target.ID && existing.Target.Provider == target.Provider && existing.Thinking == targetThinking {
				if run != nil {
					run.handoffMu.Lock()
					if run.prewalk != nil {
						run.prewalk.PromoteManual()
					}
					run.handoffMu.Unlock()
				}
				state.mu.Lock()
				if state.manualArm != nil {
					state.manualArm.Auto = false
					state.manualArm.Source = "manual"
				}
				state.mu.Unlock()
			}
			return fmt.Sprintf("Prewalk: already armed for %s/%s, waiting for the first edit/write.", existing.Target.Provider, existing.Target.ID), followUpPrompt, nil
		}

		curProvider, curModelID, err := pickProviderModel(providers, row.Model)
		if err == nil {
			curRef := piagent.ModelRef{ID: curModelID, Provider: curProvider.ID, API: curProvider.Type, BaseURL: curProvider.BaseURL}
			curSettings, _ := agentConfig().ModelSettingsFor(modelReference(curProvider, curModelID))
			curSettings = applySessionVariant(curSettings, row.Model)
			curThinking := prewalk.NormalizeThinking(curSettings.ReasoningDefault)
			if prewalk.WouldBeNoop(curRef, curThinking, target, targetThinking) {
				publishPrewalkDisarmed(sessionID, prewalk.Arm{Target: target, Thinking: targetThinking, Source: "manual"}, "noop")
				return fmt.Sprintf("Prewalk: target %s/%s already matches the active model and thinking level; nothing to switch.", target.Provider, target.ID), followUpPrompt, nil
			}
		}

		arm := prewalk.Arm{Target: target, Thinking: targetThinking, Source: "manual"}
		state.mu.Lock()
		state.manualArm = &arm
		state.mu.Unlock()
		publishPrewalkArmed(sessionID, arm)
		return fmt.Sprintf("Prewalk on: switching to %s/%s at the next edit/write (todo-gated).", target.Provider, target.ID), followUpPrompt, nil
	}

	// `/prewalk restart [from] [into] [prompt]`
	var source piagent.ModelRef
	var sourceThinking string
	if strings.TrimSpace(fromSelector) != "" {
		source, sourceThinking, err = resolvePrewalkTarget(providers, fromSelector)
		if err != nil {
			return "", "", humaBadRequest(err.Error())
		}
	} else if def := agentConfig().Model; strings.TrimSpace(def.ID) != "" && strings.TrimSpace(def.ProviderID) != "" {
		ref := def.ProviderID + "/" + def.ID
		if def.Variant != "" {
			ref += "#" + def.Variant
		}
		source, sourceThinking, err = resolvePrewalkTarget(providers, ref)
		if err != nil {
			return "", "", humaBadRequest(err.Error())
		}
	} else {
		pRow, mID, pickErr := pickProviderModel(providers, "")
		if pickErr != nil {
			return "", "", humaBadRequest(pickErr.Error())
		}
		source = piagent.ModelRef{ID: mID, Provider: pRow.ID, API: pRow.Type, BaseURL: pRow.BaseURL}
		settings, _ := agentConfig().ModelSettingsFor(modelReference(pRow, mID))
		sourceThinking = prewalk.NormalizeThinking(settings.ReasoningDefault)
	}

	// Reject a conflicting active arm BEFORE changing the active model.
	if existing, _ := currentArm(); existing != nil {
		if existing.Target.ID != target.ID || existing.Target.Provider != target.Provider || existing.Thinking != targetThinking {
			return "", "", humaBadRequest(fmt.Sprintf("Prewalk: already armed for %s/%s; run /prewalk off before switching target.", existing.Target.Provider, existing.Target.ID))
		}
	}

	if err := d.Runs.selectModel(sessionID, func() error {
		_, err := persistSessionPrewalkModel(db, sessionID, prewalkModelSpec{Model: source, Thinking: sourceThinking}, map[string]any{"restarted": true})
		return err
	}); err != nil {
		return "", "", fmt.Errorf("restart prewalk model: %w", err)
	}
	state.mu.Lock()
	state.handoff = nil
	state.mu.Unlock()

	if prewalk.WouldBeNoop(source, sourceThinking, target, targetThinking) {
		state.mu.Lock()
		state.manualArm = nil
		state.mu.Unlock()
		publishPrewalkDisarmed(sessionID, prewalk.Arm{Target: target, Thinking: targetThinking, Source: "manual"}, "noop")
		return fmt.Sprintf("Prewalk reset: using %s/%s; target matches the same model and thinking level, so no handoff was armed.", source.Provider, source.ID), followUpPrompt, nil
	}

	arm := prewalk.Arm{Target: target, Thinking: targetThinking, Source: "manual"}
	state.mu.Lock()
	state.manualArm = &arm
	state.mu.Unlock()
	publishPrewalkArmed(sessionID, arm)
	return fmt.Sprintf("Prewalk restarted: using %s/%s for planning, then switching to %s/%s at the next edit/write (todo-gated).", source.Provider, source.ID, target.Provider, target.ID), followUpPrompt, nil
}

// applyStartupPrewalk applies CLI startup flags (--prewalk, --no-prewalk,
// --prewalk-into) once to the first session that runs.
func (d Deps) applyStartupPrewalk(sessionID string, providers []model.ProviderModel, cfg agentconfig.Prewalk) {
	if !d.PrewalkStartup.Active() || !d.Runs.claimStartupPrewalk() {
		return
	}
	state := d.Runs.prewalkState(sessionID)
	if d.PrewalkStartup.NoPrewalk {
		state.mu.Lock()
		state.startupDisabled = true
		state.autoSuppressed = true
		state.mu.Unlock()
		return
	}
	selector := strings.TrimSpace(d.PrewalkStartup.PrewalkInto)
	if selector == "" {
		selector = cfg.Into
	}
	target, thinking, err := resolvePrewalkTarget(providers, selector)
	if err != nil {
		log.Printf("prewalk startup flag ignored: %v", err)
		return
	}
	arm := prewalk.Arm{Target: target, Thinking: thinking, Source: "startup"}
	state.mu.Lock()
	if state.manualArm == nil {
		state.manualArm = &arm
	}
	state.mu.Unlock()
}

// autoPrewalkOutcome is the result of evaluating auto-prewalk (suggest / on / escalate)
// for one user task.
type autoPrewalkOutcome struct {
	handoff           *prewalk.Coordinator
	escalatedModel    *piagent.ModelRef
	escalatedRow      *model.ProviderModel
	escalatedThink    string
	escalatedEncoded  string
	escalatedProvider llm.Provider
}

// prepareAutoPrewalk runs the judge and handles suggest, on, and escalate modes.
func (d Deps) prepareAutoPrewalk(
	ctx context.Context,
	db *gorm.DB,
	row *model.SessionModel,
	providers []model.ProviderModel,
	cfg agentconfig.Prewalk,
	currentModel piagent.ModelRef,
	currentThinking string,
	toolNames []string,
	initial []piagent.AgentMessage,
	replayed []piagent.AgentMessage,
) autoPrewalkOutcome {
	state := d.Runs.prewalkState(row.ID)
	mode := cfg.Auto

	var plannerTarget piagent.ModelRef
	var plannerThinking string
	var plannerRow model.ProviderModel
	hasPlanner := false
	if mode == agentconfig.PrewalkAutoEscalate {
		if strings.TrimSpace(cfg.From) == "" {
			state.warnOnce("Auto-prewalk: prewalk.from is not configured; staying on the active model.")
		} else {
			pTarget, pThink, err := resolvePrewalkTarget(providers, cfg.From)
			if err != nil {
				state.warnOnce(fmt.Sprintf("Auto-prewalk: %v; staying on the active model.", err))
			} else if !prewalk.WouldBeNoop(currentModel, currentThinking, pTarget, pThink) {
				if pRow, ok := providerByID(providers, pTarget.Provider); ok {
					plannerTarget, plannerThinking, plannerRow, hasPlanner = pTarget, pThink, pRow, true
				}
			}
		}
	}

	timeoutOverride := time.Duration(0)
	if hasPlanner {
		timeoutOverride = time.Duration(cfg.EscalateTimeoutMs) * time.Millisecond
	}

	decision, ok := classifyTaskWithContext(ctx, d.Statistics, row.ID, row.ProjectID, cfg, timeoutOverride, initial, replayed)
	if !ok {
		return autoPrewalkOutcome{}
	}

	reported := decision.Reported
	if mode == agentconfig.PrewalkAutoSuggest && decision.Armed && strings.TrimSpace(cfg.From) != "" {
		if pTarget, pThink, err := resolvePrewalkTarget(providers, cfg.From); err == nil &&
			!prewalk.WouldBeNoop(currentModel, currentThinking, pTarget, pThink) {
			reported += fmt.Sprintf("; escalate would plan on %s/%s", pTarget.Provider, pTarget.ID)
		}
	}

	var outcome autoPrewalkOutcome
	activeModel := currentModel
	activeThinking := currentThinking
	baseline := prewalkModelSpec{Model: currentModel, Thinking: currentThinking}
	escalated := false

	if mode == agentconfig.PrewalkAutoEscalate && decision.Armed && hasPlanner {
		pSettings, _ := agentConfig().ModelSettingsFor(modelReference(plannerRow, plannerTarget.ID))
		pSettings = applyThinkingOverride(pSettings, plannerThinking)
		pProvider, buildErr := llm.NewProvider(providerInputFromRow(plannerRow, plannerTarget.ID, pSettings))
		if buildErr != nil {
			state.warnOnce(fmt.Sprintf("Auto-prewalk: could not build planner %s/%s: %v; staying on the active model.", plannerTarget.Provider, plannerTarget.ID, buildErr))
		} else if encoded, err := persistSessionPrewalkModel(db, row.ID, prewalkModelSpec{
			Model:    plannerTarget,
			Thinking: plannerThinking,
		}, map[string]any{"escalated": true}); err != nil {
			state.warnOnce(fmt.Sprintf("Auto-prewalk: could not switch to %s/%s: %v; staying on the active model.", plannerTarget.Provider, plannerTarget.ID, err))
		} else {
			escalated = true
			activeModel = plannerTarget
			activeThinking = plannerThinking
			row.Model = encoded
			outcome.escalatedModel = &plannerTarget
			pRowCopy := plannerRow
			outcome.escalatedRow = &pRowCopy
			outcome.escalatedThink = plannerThinking
			outcome.escalatedEncoded = encoded
			outcome.escalatedProvider = pProvider
			state.mu.Lock()
			state.handoff = &prewalkHandoffRecord{
				Target:        plannerTarget,
				TargetVariant: plannerThinking,
				Auto:          true,
				RestoreTo:     baseline,
				Escalated:     true,
			}
			state.mu.Unlock()
		}
	}

	armed := false
	if decision.Armed && (mode == agentconfig.PrewalkAutoOn || mode == agentconfig.PrewalkAutoEscalate) {
		target, targetThinking, resolved := d.resolveAutoPrewalkTarget(state, providers, cfg, mode, escalated, baseline)
		if resolved && !prewalk.WouldBeNoop(activeModel, activeThinking, target, targetThinking) {
			source := "auto"
			if escalated {
				source = "escalate"
			}
			arm := prewalk.Arm{
				Target:   target,
				Thinking: targetThinking,
				Auto:     true,
				Source:   source,
			}
			outcome.handoff = prewalk.New(&arm, prewalk.HasGateTool(toolNames))
			armed = true
			publishPrewalkArmed(row.ID, arm)
		}
	}

	decisionPayload := map[string]any{
		"sessionID":   row.ID,
		"route":       string(decision.Route),
		"probability": decision.Probability,
		"armed":       armed,
		"reported":    reported != "",
		"escalated":   escalated,
	}
	if reported != "" {
		decisionPayload["summary"] = reported
	}
	contract.PublishTypedEvent("session.prewalk.decision", decisionPayload)
	return outcome
}

func (d Deps) resolveAutoPrewalkTarget(
	state *prewalkSessionState,
	providers []model.ProviderModel,
	cfg agentconfig.Prewalk,
	mode string,
	escalated bool,
	baseline prewalkModelSpec,
) (piagent.ModelRef, string, bool) {
	selector := cfg.EffectiveAutoTarget()
	if selector == agentconfig.PrewalkInitialTarget {
		if escalated {
			return baseline.Model, baseline.Thinking, true
		}
		if mode == agentconfig.PrewalkAutoEscalate {
			return piagent.ModelRef{}, "", false
		}
		fallback := strings.TrimSpace(cfg.Into)
		if fallback == "" || fallback == agentconfig.PrewalkInitialTarget {
			state.warnOnce("Auto-prewalk: target @initial requires prewalk.auto: escalate.")
			return piagent.ModelRef{}, "", false
		}
		state.warnOnce(fmt.Sprintf("Auto-prewalk: target @initial needs prewalk.auto: escalate; handing off to %s instead.", fallback))
		selector = fallback
	}
	target, thinking, err := resolvePrewalkTarget(providers, selector)
	if err != nil {
		state.warnOnce(fmt.Sprintf("Auto-prewalk not armed: %v", err))
		return piagent.ModelRef{}, "", false
	}
	return target, thinking, true
}

func (d Deps) recordFiredPrewalk(sessionID string, arm prewalk.Arm, source prewalkModelSpec) {
	state := d.Runs.prewalkState(sessionID)
	state.mu.Lock()
	state.manualArm = nil
	restoreTo := source
	escalated := false
	if arm.Auto && state.handoff != nil && state.handoff.Escalated {
		restoreTo = state.handoff.RestoreTo
		escalated = true
	}
	state.handoff = &prewalkHandoffRecord{
		Target:        arm.Target,
		TargetVariant: arm.Thinking,
		Auto:          arm.Auto,
		RestoreTo:     restoreTo,
		Escalated:     escalated,
	}
	state.mu.Unlock()
	publishPrewalkDisarmed(sessionID, arm, "fired")
}

// userText is a user message's text, which is all the judge is shown.
func userText(message piagent.UserMessage) string {
	switch content := message.Content.(type) {
	case piagent.UserText:
		return strings.TrimSpace(string(content))
	case piagent.UserBlocks:
		var b strings.Builder
		for _, block := range content {
			if text, ok := block.(piagent.TextContent); ok {
				b.WriteString(text.Text)
			}
		}
		return strings.TrimSpace(b.String())
	}
	return ""
}
