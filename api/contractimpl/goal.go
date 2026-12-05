package contractimpl

import (
	"auth/api/contract"
	"auth/internal/goal"
	"auth/utils"
	"context"
	"errors"
	"github.com/danielgtaylor/huma/v2"
	"gorm.io/gorm"
	"strings"
	"unicode"
)

func goalPrefix(text string) (string, bool) {
	s := strings.TrimSpace(text)
	i := strings.IndexFunc(s, unicode.IsSpace)
	if i < 0 {
		return "", s == "/goal"
	}
	return strings.TrimSpace(s[i:]), s[:i] == "/goal"
}
func goalView(g *goal.State) *contract.SessionGoal {
	if g == nil {
		return nil
	}
	return &contract.SessionGoal{ID: g.ID, Objective: g.Objective, Status: g.Status, Rounds: g.Rounds, MaxRounds: g.MaxRounds, Stalls: g.Stalls, Boot: g.Boot, UpdatedAt: g.UpdatedAt, Reason: g.Reason}
}
func (d Deps) goalStore() goal.Store {
	return goal.Store{Boot: d.StartedAt.UTC().Format("20060102T150405.000000000Z"), MaxRounds: utils.Current().Goal.Defaults().MaxRounds}
}
func (d Deps) goalAction(db *gorm.DB, sid string, c goal.Command, reason string) (*contract.SessionGoalResponse, error) {
	d.Runs.admissions.Lock()
	defer d.Runs.admissions.Unlock()
	before, err := goal.Latest(db, sid)
	if err != nil {
		return nil, err
	}
	if c.Action == "interrupt" {
		if before == nil || before.Status != "active" {
			return &contract.SessionGoalResponse{Body: contract.SessionGoalResponseBody{Data: goalView(before)}}, nil
		}
		c.Action = "pause"
	}
	g, err := d.goalStore().Apply(db, sid, c, reason)
	if errors.Is(err, goal.ErrConflict) {
		return nil, huma.Error409Conflict(err.Error())
	}
	if err != nil {
		return nil, err
	}
	if (c.Action == "set" || c.Action == "resume") && g != nil {
		d.wakePrompts(context.Background(), db, sid)
	}
	view := goalView(g)
	if before != nil && g == nil || g != nil && (before == nil || before.UpdatedAt != g.UpdatedAt) {
		data := map[string]any{"sessionID": sid, "goal": view}
		if c.Action == "set" {
			contract.PublishTypedEvent("session.goal.set", data)
		}
		contract.PublishTypedEvent("session.goal.changed", data)
		if g == nil {
			contract.PublishTypedEvent("session.goal.ended", map[string]any{"sessionID": sid, "id": before.ID, "status": "cleared", "reason": "user"})
		}
	}
	return &contract.SessionGoalResponse{Body: contract.SessionGoalResponseBody{Data: view}}, nil
}
func (d Deps) goalCommand(db *gorm.DB, sid, text string) (*contract.SessionGoalResponse, error) {
	c, err := goal.ParseCommand(text)
	if err != nil {
		return nil, humaBadRequest(err.Error())
	}
	cfg := utils.Current().Goal.Defaults()
	if c.Model == "" {
		c.Model = cfg.Model
	}
	if c.TokenBudget == 0 && !strings.Contains(text, "--tokens") {
		c.TokenBudget = cfg.TokenBudget
	}
	return d.goalAction(db, sid, c, "")
}
func (d Deps) sessionGoal(sid, action string) (any, error) {
	db, err := d.db()
	if err != nil {
		return nil, err
	}
	if _, err = d.sessionAt(db, sid); err != nil {
		return nil, err
	}
	return d.goalAction(db, sid, goal.Command{Action: action}, "")
}
