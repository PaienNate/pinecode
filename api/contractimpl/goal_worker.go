package contractimpl

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"gorm.io/gorm"

	piagent "github.com/PaienNate/pineagent"

	"auth/api/contract"
	"auth/internal/core/goal"
	"auth/internal/llm"
	"auth/model"
	"auth/service/session"
	"auth/utils"
)

type goalWork struct {
	state            *goal.State
	synthetic        bool
	kind             string
	outcome, failure string
	cause            error
	tools            int
}

func (d Deps) ownsGoal(db *gorm.DB, sid string, g *goal.State) (bool, error) {
	now, err := goal.Latest(db, sid)
	return d.sameActiveGoal(now, g), err
}
func (d Deps) sameActiveGoal(now, g *goal.State) bool {
	return now != nil && now.ID == g.ID && now.Status == "active" && now.Boot == d.goalStore().Boot && now.UpdatedAt == g.UpdatedAt
}
func (d Deps) goalInput(db *gorm.DB, sid string, w *goalWork) ([]piagent.AgentMessage, []string, error) {
	d.Runs.admissions.Lock()
	defer d.Runs.admissions.Unlock()
	ok, err := d.ownsGoal(db, sid, w.state)
	if !ok || err != nil {
		return nil, nil, err
	}
	pending, err := inboxPending(db, sid)
	if err != nil || len(pending) > 0 {
		return nil, nil, err
	}
	g := w.state
	text := fmt.Sprintf("Work toward this objective. Verify the result with evidence; do not ask the user to clear the goal.\nObjective: %s", g.Objective)
	if g.Reason != "" {
		text += "\nPrevious review: " + g.Reason
	}
	if w.kind == "wrapup" {
		text = "Summarize progress and remaining work. Do not start new work or call tools.\nObjective: " + g.Objective
	}
	id := newMessageID()
	now := time.Now().UnixMilli()
	desc := fmt.Sprintf("Goal · %s · %d/%d", w.kind, g.Rounds, g.MaxRounds)
	marker := llm.GoalTurn{Kind: w.kind, Index: g.Rounds, Limit: g.MaxRounds, Objective: g.Objective, Reason: g.Reason}
	data := map[string]any{"role": "user", "content": text, "timestamp": now, "goal": g.ID, "goal_turn": marker, "description": desc}
	if err := session.Append(db, sid, session.Entry{ID: id, Type: "message", Data: data, Created: now}); err != nil {
		return nil, nil, err
	}
	contract.PublishEvent(map[string]any{"id": "evt_" + strings.TrimPrefix(id, "msg_"), "created": now, "type": "session.synthetic", "data": map[string]any{"sessionID": sid, "text": text, "description": desc, "metadata": map[string]any{"source": "goal", "kind": w.kind}}})
	return []piagent.AgentMessage{piagent.UserMessage{Content: piagent.UserText(text), Timestamp: now}}, []string{id}, nil
}
func goalDigest(db *gorm.DB, sid, id string, budget int) (string, error) {
	var rows []model.SessionEntryModel
	err := db.Select("data").Where("session_id = ? AND type = 'message' AND json_extract(data,'$.goal') = ?", sid, id).Order("seq DESC").Limit(256).Find(&rows).Error
	if err != nil {
		return "", err
	}
	var evidence []goal.Evidence
	if len(rows) == 256 {
		evidence = append(evidence, goal.Evidence{Goal: id, Role: "assistant", Content: "Earlier steps omitted; treat missing evidence as unverified"})
	}
	for i := len(rows) - 1; i >= 0; i-- {
		var m map[string]any
		if err := json.Unmarshal([]byte(rows[i].Data), &m); err != nil {
			return "", err
		}
		role := stringOf(m["role"])
		if role == "assistant" {
			blocks, _ := m["content"].([]any)
			for _, item := range blocks {
				block, _ := item.(map[string]any)
				if block["type"] == "toolCall" {
					args, err := json.Marshal(block["arguments"])
					if err != nil {
						return "", err
					}
					evidence = append(evidence, goal.Evidence{Goal: id, Role: "toolCall", Tool: stringOf(block["name"]), Content: string(args)})
				}
			}
		}
		text := flattenText(m["content"])
		if m["isError"] == true {
			text = "ERROR: " + text
		}
		evidence = append(evidence, goal.Evidence{Goal: id, Role: role, Tool: stringOf(m["toolName"]), Content: text})
	}
	return goal.BuildDigest(id, evidence, budget), nil
}
func (d Deps) saveGoal(db *gorm.DB, sid string, was, next *goal.State) error {
	d.Runs.admissions.Lock()
	defer d.Runs.admissions.Unlock()
	if err := d.goalStore().Save(db, sid, was, next); err != nil {
		if errors.Is(err, goal.ErrConflict) {
			return nil
		}
		return err
	}
	contract.PublishTypedEvent("session.goal.changed", map[string]any{"sessionID": sid, "goal": goalView(next)})
	if next == nil {
		contract.PublishTypedEvent("session.goal.ended", map[string]any{"sessionID": sid, "id": was.ID, "status": "cleared", "reason": "Provider or storage unavailable; fix the issue and set the goal again"})
		return nil
	}
	if next.Status == "complete" {
		contract.PublishTypedEvent("session.goal.ended", map[string]any{"sessionID": sid, "id": next.ID, "status": next.Status, "reason": next.Reason})
	}
	return nil
}
func (d Deps) appendGoalWork(db *gorm.DB, sid string, entry session.Entry, id string, tokens int64) error {
	d.Runs.admissions.Lock()
	defer d.Runs.admissions.Unlock()
	return db.Transaction(func(tx *gorm.DB) error {
		if err := session.Append(tx, sid, entry); err != nil {
			return err
		}
		return goal.ChargeWork(tx, sid, id, tokens)
	})
}
func (d Deps) finishGoal(ctx context.Context, db *gorm.DB, sid string, w *goalWork) error {
	g, err := goal.Latest(db, sid)
	if err != nil || !d.sameActiveGoal(g, w.state) {
		return err
	}
	next := *g
	// The budget grants one summary, not a new retry allowance.
	if w.kind == "wrapup" {
		next = goal.EndBudget(next)
		if w.outcome != "succeeded" && w.failure != "" {
			next.Reason += "; summary failed: " + w.failure
		}
		return d.saveGoal(db, sid, g, &next)
	}
	if w.outcome != "succeeded" {
		if w.cause == nil {
			w.cause = errors.New(w.failure)
		}
		return d.failGoal(db, sid, g, next, w.cause)
	}
	if next.NextKind() == "wrapup" {
		next.Reason = "Token budget exhausted; summarizing"
		return d.saveGoal(db, sid, g, &next)
	}
	pending, err := inboxPending(db, sid)
	if err != nil {
		return err
	}
	if len(pending) > 0 {
		return d.saveGoal(db, sid, g, &next)
	}
	cfg := utils.Current().Goal.Defaults()
	digest, err := goalDigest(db, sid, g.ID, cfg.DigestBudget)
	if err != nil {
		return err
	}
	v, err := d.reviewGoal(ctx, db, sid, g, digest, false)
	if err == nil {
		v, err = goal.Verify(v, cfg.Verify, func() (goal.Verdict, error) { return d.reviewGoal(ctx, db, sid, g, digest, true) })
	}
	if err != nil {
		return d.failGoal(db, sid, g, next, err)
	} else {
		next.Failures = 0
		next = goal.Advance(next, v, w.tools, cfg.MaxStalls)
	}
	return d.saveGoal(db, sid, g, &next)
}

func (d Deps) failGoal(db *gorm.DB, sid string, g *goal.State, next goal.State, cause error) error {
	next.Reason = cause.Error()
	switch goal.FailurePolicy(cause, g.Failures) {
	case "clear":
		return d.saveGoal(db, sid, g, nil)
	case "retry":
		next.Failures++
		next.Reason = "Temporary provider failure: " + next.Reason
	default:
		next.Status = "paused"
		if llm.IsContextOverflow(cause) {
			next.Reason = "Context full; compact the session or start a new one"
		}
	}
	return d.saveGoal(db, sid, g, &next)
}
