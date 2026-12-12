package contractimpl

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"time"

	"gorm.io/gorm"

	"auth/internal/core/goal"
	"auth/utils"
)

func (d Deps) reviewGoal(ctx context.Context, db *gorm.DB, sid string, g *goal.State, digest string, verify bool) (goal.Verdict, error) {
	row, err := d.sessionAt(db, sid)
	if err != nil {
		return goal.Verdict{}, err
	}
	if g.Model != "" {
		pid, mid, ok := strings.Cut(g.Model, "/")
		if !ok || pid == "" || mid == "" {
			return goal.Verdict{}, errors.New("goal judge model must be provider/model")
		}
		ref, err := json.Marshal(map[string]string{"providerID": pid, "id": mid})
		if err != nil {
			return goal.Verdict{}, err
		}
		row.Model = string(ref)
	}
	judge, _, _, err := d.summarizerFor(db, *row)
	if err != nil {
		return goal.Verdict{}, err
	}
	ctx, cancel := context.WithTimeout(ctx, time.Duration(utils.Current().Goal.Defaults().JudgeTimeout)*time.Second)
	defer cancel()
	res, err := judge.Complete(ctx, goal.ReviewMessages(g.Objective, digest, verify), nil)
	if err != nil {
		return goal.Verdict{}, err
	}
	if res == nil {
		return goal.Verdict{}, errors.New("empty goal review")
	}
	v := goal.ParseVerdict(res.Content)
	if v.Verdict == "met" {
		var count int64
		if err := db.Table("session_entry").Where("session_id = ? AND type = 'message' AND json_extract(data,'$.goal') = ? AND json_extract(data,'$.role') = 'toolResult'", sid, g.ID).Count(&count).Error; err != nil {
			return goal.Verdict{}, err
		}
		if count == 0 || !strings.Contains(digest, "tool result ") {
			v.Verdict = "not_met"
			v.Reason = "No observed tool results to verify completion"
		}
	}
	return v, nil
}
