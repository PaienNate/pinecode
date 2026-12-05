package contractimpl

import (
	"auth/internal/goal"
	"context"
	"encoding/json"
	"fmt"
	"gorm.io/gorm"
	"strings"
	"time"
)

func (d Deps) reviewGoal(ctx context.Context, db *gorm.DB, sid string, g *goal.State, digest string, verify bool) (goal.Verdict, error) {
	row, err := d.sessionAt(db, sid)
	if err != nil {
		return goal.Verdict{}, err
	}
	if g.Model != "" {
		pid, mid, ok := strings.Cut(g.Model, "/")
		if !ok || pid == "" || mid == "" {
			return goal.Verdict{}, fmt.Errorf("goal judge model must be provider/model")
		}
		ref, err := json.Marshal(map[string]string{"providerID": pid, "id": mid})
		if err != nil {
			return goal.Verdict{}, err
		}
		row.Model = string(ref)
	}
	judge, _, err := d.summarizerFor(db, *row)
	if err != nil {
		return goal.Verdict{}, err
	}
	ctx, cancel := context.WithTimeout(ctx, 90*time.Second)
	defer cancel()
	res, err := judge.Complete(ctx, goal.ReviewMessages(g.Objective, digest, verify), nil)
	if err != nil {
		return goal.Verdict{}, err
	}
	if res == nil {
		return goal.Verdict{}, fmt.Errorf("empty goal review")
	}
	v := goal.ParseVerdict(res.Content)
	if v.Verdict == "met" && !strings.Contains(digest, "tool result ") {
		v.Verdict = "not_met"
		v.Reason = "No observed tool results to verify completion"
	}
	return v, nil
}
