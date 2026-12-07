package contractimpl

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"gorm.io/gorm"

	"auth/api/contract"
	"auth/internal/agentconfig"
	"auth/internal/piagent"
	"auth/internal/prewalk"
	"auth/internal/statistics"
	"auth/model"
)

func seedPrewalkProviders(t *testing.T, db *gorm.DB, rows ...model.ProviderModel) {
	t.Helper()
	if err := db.AutoMigrate(&model.ProviderModel{}); err != nil {
		t.Fatalf("migrate provider: %v", err)
	}
	for _, row := range rows {
		if err := db.Create(&row).Error; err != nil {
			t.Fatalf("seed provider %s: %v", row.ID, err)
		}
	}
}

func drainEvents(ch <-chan map[string]any) []map[string]any {
	var out []map[string]any
	for {
		select {
		case ev := <-ch:
			out = append(out, ev)
		default:
			return out
		}
	}
}

func hasEvent(events []map[string]any, kind string) bool {
	for _, ev := range events {
		if ev["type"] == kind {
			return true
		}
	}
	return false
}

func TestPrewalkAutoTaskScopingRestoresSourceOnNextTask(t *testing.T) {
	db := newCompactionDB(t)
	seedPrewalkProviders(t, db,
		model.ProviderModel{ID: "prv_big", Name: "big", Type: "openai", BaseURL: "http://127.0.0.1:1/v1", Enabled: true, DefaultModel: "opus"},
		model.ProviderModel{ID: "prv_smol", Name: "smol", Type: "openai", BaseURL: "http://127.0.0.1:2/v1", Enabled: true, DefaultModel: "mini"},
	)

	const sid = "ses_test"
	sourceModel := piagent.ModelRef{ID: "opus", Provider: "prv_big"}
	targetModel := piagent.ModelRef{ID: "mini", Provider: "prv_smol"}
	deps := Deps{DB: db, Runs: newRunRegistry()}

	// Simulate an auto handoff completing from opus#high to mini#low.
	arm := prewalk.Arm{Target: targetModel, Thinking: "low", Auto: true, Source: "auto"}
	if err := recordPrewalkHandoffArm(db, sid, arm); err != nil {
		t.Fatalf("record handoff: %v", err)
	}
	deps.recordFiredPrewalk(sid, arm, prewalkModelSpec{Model: sourceModel, Thinking: "high"})

	// Auto handoffs must not mark configured prewalk as permanently spent.
	if prewalkSpent(db, sid) {
		t.Fatal("auto handoff marked session prewalkSpent")
	}

	var row model.SessionModel
	if err := db.First(&row, "id = ?", sid).Error; err != nil {
		t.Fatal(err)
	}
	var providers []model.ProviderModel
	db.Find(&providers)

	// Next user task returns to sourceModel#high.
	deps.beginAutoTask(db, &row, providers)
	pRow, mID, err := pickProviderModel(providers, row.Model)
	if err != nil {
		t.Fatalf("pick model after restore: %v", err)
	}
	if pRow.ID != "prv_big" || mID != "opus" || sessionModelVariant(row.Model) != "high" {
		t.Fatalf("restored model = %s/%s#%s, want prv_big/opus#high", pRow.ID, mID, sessionModelVariant(row.Model))
	}

	// If a manual selection (even variant-only) occurs after an auto handoff,
	// the next task must keep the user's selection instead of restoring.
	if err := recordPrewalkHandoffArm(db, sid, arm); err != nil {
		t.Fatal(err)
	}
	deps.recordFiredPrewalk(sid, arm, prewalkModelSpec{Model: sourceModel, Thinking: "high"})
	variant := "medium"
	if _, err := deps.sessionSwitchModel(&contract.SessionSwitchModelRequest{
		SessionID: sid,
		Body: contract.SessionSwitchModelRequestBody{
			Model: contract.ModelRef{ID: "mini", ProviderID: "prv_smol", Variant: &variant},
		},
	}); err != nil {
		t.Fatalf("manual variant switch: %v", err)
	}
	db.First(&row, "id = ?", sid)
	deps.beginAutoTask(db, &row, providers)
	pRow, mID, _ = pickProviderModel(providers, row.Model)
	if pRow.ID != "prv_smol" || mID != "mini" || sessionModelVariant(row.Model) != "medium" {
		t.Fatalf("manual selection was overwritten by beginAutoTask: %s/%s#%s", pRow.ID, mID, sessionModelVariant(row.Model))
	}
}

func TestPrewalkSlashCommandsArmOffRestart(t *testing.T) {
	db := newCompactionDB(t)
	seedPrewalkProviders(t, db,
		model.ProviderModel{ID: "prv_big", Name: "big", Type: "openai", BaseURL: "http://127.0.0.1:1/v1", Enabled: true, DefaultModel: "opus"},
		model.ProviderModel{ID: "prv_smol", Name: "smol", Type: "openai", BaseURL: "http://127.0.0.1:2/v1", Enabled: true, DefaultModel: "mini"},
		model.ProviderModel{ID: "prv_alt", Name: "alt", Type: "openai", BaseURL: "http://127.0.0.1:3/v1", Enabled: true, DefaultModel: "haiku"},
	)

	const sid = "ses_test"
	initialModel, _ := json.Marshal(contract.ModelRef{ID: "opus", ProviderID: "prv_big"})
	db.Model(&model.SessionModel{}).Where("id = ?", sid).Update("model", string(initialModel))

	deps := Deps{DB: db, Runs: newRunRegistry()}
	events, cancel := contract.SubscribeEvents()
	defer cancel()

	// `/prewalk smol/mini` arms the handoff and publishes session.prewalk.armed.
	msg, err := deps.prewalkCommand(db, sid, "smol/mini")
	if err != nil {
		t.Fatalf("/prewalk smol/mini: %v", err)
	}
	if !strings.Contains(msg, "Prewalk on") {
		t.Fatalf("unexpected arm message: %q", msg)
	}
	if evs := drainEvents(events); !hasEvent(evs, "session.prewalk.armed") {
		t.Fatalf("expected session.prewalk.armed event, got %+v", evs)
	}

	// `/prewalk off extra` must reject without canceling the pending handoff.
	if _, err := deps.prewalkCommand(db, sid, "off extra"); err == nil {
		t.Fatal("expected usage error for '/prewalk off extra'")
	}
	state := deps.Runs.prewalkState(sid)
	if state.manualArm == nil {
		t.Fatal("invalid '/prewalk off extra' disarmed pending handoff")
	}

	// `/prewalk restart big/opus alt/haiku` must reject while armed for a different target
	// BEFORE changing the active model.
	if _, err := deps.prewalkCommand(db, sid, "restart big/opus alt/haiku"); err == nil {
		t.Fatal("expected restart to reject conflicting active arm")
	}

	// `/prewalk off` cancels idempotently, emits session.prewalk.disarmed, sets autoSuppressed,
	// and keeps the active model untouched.
	msg, err = deps.prewalkCommand(db, sid, "off")
	if err != nil {
		t.Fatalf("/prewalk off: %v", err)
	}
	if !strings.Contains(msg, "Prewalk off") {
		t.Fatalf("unexpected off message: %q", msg)
	}
	if evs := drainEvents(events); !hasEvent(evs, "session.prewalk.disarmed") {
		t.Fatalf("expected session.prewalk.disarmed event, got %+v", evs)
	}
	if !state.autoSuppressed || state.manualArm != nil {
		t.Fatalf("state after off: autoSuppressed=%v manualArm=%v", state.autoSuppressed, state.manualArm)
	}
	msg2, err := deps.prewalkCommand(db, sid, "off")
	if err != nil || !strings.Contains(msg2, "already off") {
		t.Fatalf("second /prewalk off = %q, %v", msg2, err)
	}

	// `/prewalk restart big/opus smol/mini` moves session to big/opus and arms smol/mini.
	smolModel, _ := json.Marshal(contract.ModelRef{ID: "mini", ProviderID: "prv_smol"})
	db.Model(&model.SessionModel{}).Where("id = ?", sid).Update("model", string(smolModel))
	msg, err = deps.prewalkCommand(db, sid, "restart big/opus smol/mini")
	if err != nil {
		t.Fatalf("/prewalk restart: %v", err)
	}
	if !strings.Contains(msg, "Prewalk restarted") {
		t.Fatalf("unexpected restart message: %q", msg)
	}
	var row model.SessionModel
	db.First(&row, "id = ?", sid)
	if !strings.Contains(row.Model, "opus") || state.manualArm == nil || state.manualArm.Target.ID != "mini" {
		t.Fatalf("after restart: row.Model=%s arm=%+v", row.Model, state.manualArm)
	}

	// Noop detection: `/prewalk big/opus` when already on big/opus disarms as noop.
	_, _ = deps.prewalkCommand(db, sid, "off")
	drainEvents(events)
	msg, err = deps.prewalkCommand(db, sid, "big/opus")
	if err != nil {
		t.Fatalf("/prewalk noop: %v", err)
	}
	if !strings.Contains(msg, "already matches") {
		t.Fatalf("expected noop notice, got %q", msg)
	}
	if state.manualArm != nil {
		t.Fatalf("noop arm was retained: %+v", state.manualArm)
	}
	if evs := drainEvents(events); !hasEvent(evs, "session.prewalk.disarmed") {
		t.Fatalf("expected session.prewalk.disarmed for noop, got %+v", evs)
	}

	// Same model with different thinking level is NOT a noop.
	msg, err = deps.prewalkCommand(db, sid, "big/opus#high")
	if err != nil || !strings.Contains(msg, "Prewalk on") || state.manualArm == nil || state.manualArm.Thinking != "high" {
		t.Fatalf("same model different thinking failed: msg=%q err=%v arm=%+v", msg, err, state.manualArm)
	}
}

func TestPrewalkStartupFlagsAndFallbackDegradation(t *testing.T) {
	providers := []model.ProviderModel{
		{ID: "prv_off", Name: "anthropic", Type: "anthropic", Enabled: false, DefaultModel: "sonnet"},
		{ID: "prv_on", Name: "openai", Type: "openai", Enabled: true, DefaultModel: "gpt-4o"},
	}

	// Comma-separated fallback skips disabled provider.
	target, _, err := resolvePrewalkTarget(providers, "anthropic/sonnet,openai/gpt-4o")
	if err != nil || target.Provider != "prv_on" || target.ID != "gpt-4o" {
		t.Fatalf("fallback resolve = %+v, %v", target, err)
	}

	// Startup `--no-prewalk` suppresses auto and disables configured prewalk on first session only.
	deps := Deps{
		Runs:           newRunRegistry(),
		PrewalkStartup: prewalk.StartupOptions{NoPrewalk: true},
	}
	deps.applyStartupPrewalk("ses_1", providers, agentconfig.Prewalk{Enabled: true, Into: "openai/gpt-4o"})
	s1 := deps.Runs.prewalkState("ses_1")
	if !s1.startupDisabled || !s1.autoSuppressed {
		t.Fatalf("first session not suppressed: %+v", s1)
	}
	deps.applyStartupPrewalk("ses_2", providers, agentconfig.Prewalk{Enabled: true, Into: "openai/gpt-4o"})
	s2 := deps.Runs.prewalkState("ses_2")
	if s2.startupDisabled || s2.autoSuppressed {
		t.Fatalf("second session inherited startup --no-prewalk: %+v", s2)
	}

	// Startup `--prewalk-into` with unusable provider degrades gracefully (leaves unarmed).
	depsBad := Deps{
		Runs:           newRunRegistry(),
		PrewalkStartup: prewalk.StartupOptions{PrewalkInto: "anthropic/sonnet"},
	}
	depsBad.applyStartupPrewalk("ses_3", providers, agentconfig.Prewalk{})
	if depsBad.Runs.prewalkState("ses_3").manualArm != nil {
		t.Fatal("disabled startup target should leave prewalk unarmed")
	}
}

func TestPrewalkResetForNewSessionRestoresPlanningModel(t *testing.T) {
	db := newCompactionDB(t)
	seedPrewalkProviders(t, db,
		model.ProviderModel{ID: "prv_big", Name: "big", Type: "openai", BaseURL: "http://127.0.0.1:1/v1", Enabled: true, DefaultModel: "opus"},
		model.ProviderModel{ID: "prv_smol", Name: "smol", Type: "openai", BaseURL: "http://127.0.0.1:2/v1", Enabled: true, DefaultModel: "mini"},
	)

	const sid = "ses_test"
	deps := Deps{DB: db, Runs: newRunRegistry()}
	source := piagent.ModelRef{ID: "opus", Provider: "prv_big"}
	target := piagent.ModelRef{ID: "mini", Provider: "prv_smol"}
	arm := prewalk.Arm{Target: target, Auto: true, Source: "auto"}
	if err := recordPrewalkHandoffArm(db, sid, arm); err != nil {
		t.Fatal(err)
	}
	deps.recordFiredPrewalk(sid, arm, prewalkModelSpec{Model: source, Thinking: "high"})

	// Suppress auto with `/prewalk off`, then run `/new` reset.
	if _, err := deps.prewalkCommand(db, sid, "off"); err != nil {
		t.Fatal(err)
	}
	if err := deps.resetPrewalkForNewSession(db, sid); err != nil {
		t.Fatalf("resetPrewalkForNewSession: %v", err)
	}

	state := deps.Runs.prewalkState(sid)
	if state.autoSuppressed || state.startupDisabled || state.handoff != nil {
		t.Fatalf("reset did not clear session prewalk state: %+v", state)
	}
	var row model.SessionModel
	db.First(&row, "id = ?", sid)
	if !strings.Contains(row.Model, "opus") || sessionModelVariant(row.Model) != "high" {
		t.Fatalf("reset did not restore planning model: %s", row.Model)
	}
}

func TestPrewalkEscalateModeInitialTargetAndJudgeStatistics(t *testing.T) {
	db := newCompactionDB(t)
	seedPrewalkProviders(t, db,
		model.ProviderModel{ID: "prv_plan", Name: "plan", Type: "openai", BaseURL: "http://127.0.0.1:1/v1", Enabled: true, DefaultModel: "opus"},
		model.ProviderModel{ID: "prv_work", Name: "work", Type: "openai", BaseURL: "http://127.0.0.1:2/v1", Enabled: true, DefaultModel: "sonnet"},
	)

	judgeServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"answers":{"q":{"answer":"true","probability":0.88}},"usage":{"input_tokens":120,"output_tokens":8}}`))
	}))
	defer judgeServer.Close()

	statsStore := statistics.New(filepath.Join(t.TempDir(), "stats"))
	const sid = "ses_test"
	startModel, _ := json.Marshal(contract.ModelRef{ID: "sonnet", ProviderID: "prv_work"})
	db.Model(&model.SessionModel{}).Where("id = ?", sid).Update("model", string(startModel))

	var row model.SessionModel
	db.First(&row, "id = ?", sid)
	var providers []model.ProviderModel
	db.Find(&providers)

	deps := Deps{DB: db, Runs: newRunRegistry(), Statistics: statsStore}
	cfg := agentconfig.Prewalk{
		From:              "plan/opus#high",
		Auto:              agentconfig.PrewalkAutoEscalate,
		AutoTarget:        agentconfig.PrewalkInitialTarget,
		Threshold:         0.70,
		EscalateTimeoutMs: 2000,
		JudgeURL:          judgeServer.URL,
		JudgeModel:        "jev-latest",
		JudgeTimeout:      4,
	}.Defaults()

	events, cancel := contract.SubscribeEvents()
	defer cancel()

	outcome := deps.prepareAutoPrewalk(
		context.Background(),
		db,
		&row,
		providers,
		cfg,
		piagent.ModelRef{ID: "sonnet", Provider: "prv_work"},
		"",
		[]string{"read", "edit", "todowrite"},
		[]piagent.AgentMessage{piagent.UserMessage{Content: piagent.UserText("trace subsystem and fix bug")}},
		nil,
	)

	if outcome.escalatedModel == nil || outcome.escalatedModel.ID != "opus" {
		t.Fatalf("expected escalation to opus, got %+v", outcome.escalatedModel)
	}
	if outcome.handoff == nil {
		t.Fatal("expected escalate to arm handoff back to @initial")
	}
	arm, ok := outcome.handoff.Arm()
	if !ok || arm.Target.ID != "sonnet" || arm.Target.Provider != "prv_work" || !arm.Auto {
		t.Fatalf("unexpected @initial arm: %+v (ok=%v)", arm, ok)
	}
	evs := drainEvents(events)
	if !hasEvent(evs, "session.prewalk.armed") || !hasEvent(evs, "session.prewalk.decision") {
		t.Fatalf("missing expected prewalk events: %+v", evs)
	}

	// Verify judge usage was recorded with Source == "prewalk-judge".
	recorded, err := statsStore.Events()
	if err != nil {
		t.Fatalf("read statistics: %v", err)
	}
	foundJudge := false
	for _, ev := range recorded {
		if ev.Source == "prewalk-judge" && ev.Kind == "call" && ev.Input != nil && *ev.Input == 120 {
			foundJudge = true
		}
	}
	if !foundJudge {
		t.Fatalf("expected prewalk-judge usage record with 120 input tokens, got %+v", recorded)
	}
}
