package goal

import (
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"gorm.io/gorm"

	"auth/model"
	"auth/service/session"
)

var ErrConflict = errors.New("goal changed or action not applicable")

type State struct {
	Failures    int      `json:"failures,omitempty"`
	LastCheck   *Verdict `json:"lastCheck,omitempty"`
	ID          string   `json:"id"`
	Objective   string   `json:"objective"`
	Status      string   `json:"status"`
	Reason      string   `json:"reason,omitempty"`
	Rounds      int      `json:"rounds"`
	TotalRounds int      `json:"totalRounds,omitempty"`
	MaxRounds   int      `json:"maxRounds"`
	Stalls      int      `json:"stalls"`
	Boot        string   `json:"boot"`
	UpdatedAt   int64    `json:"updatedAt"`
	Model       string   `json:"model,omitempty"`
	TokenBudget int64    `json:"tokenBudget,omitempty"`
	TokensUsed  int64    `json:"tokensUsed,omitempty"`
}

type Store struct {
	Boot      string
	MaxRounds int
}

type progress struct {
	Failures    int      `json:"failures,omitempty"`
	LastCheck   *Verdict `json:"lastCheck,omitempty"`
	Status      string   `json:"status"`
	Reason      string   `json:"reason"`
	Rounds      int      `json:"rounds"`
	TotalRounds int      `json:"totalRounds,omitempty"`
	Stalls      int      `json:"stalls"`
	TokensUsed  int64    `json:"tokensUsed"`
	UpdatedAt   int64    `json:"updatedAt"`
}
type record struct {
	Kind     string    `json:"kind"`
	Goal     *State    `json:"goal,omitempty"`
	ID       string    `json:"id,omitempty"`
	Progress *progress `json:"progress,omitempty"`
}

// Each event contains the cumulative counters. Only the last event and its
// preceding snapshot are needed, even when thousands of messages intervene.
func Latest(db *gorm.DB, sid string) (*State, error) {
	q := db.Model(&model.SessionEntryModel{}).Where("session_id = ? AND type = ?", sid, "goal")
	var tail model.SessionEntryModel
	r := q.Session(&gorm.Session{}).Order("seq DESC").Limit(1).Find(&tail)
	if r.Error != nil || r.RowsAffected == 0 {
		return nil, r.Error
	}
	var e record
	if err := json.Unmarshal([]byte(tail.Data), &e); err != nil {
		return nil, err
	}
	if e.Kind == "snapshot" {
		return e.Goal, nil
	}
	if e.Kind != "event" || e.Progress == nil {
		return nil, fmt.Errorf("invalid goal entry %s", tail.ID)
	}
	var row model.SessionEntryModel
	if err := q.Where("seq < ? AND json_extract(data, '$.kind') = 'snapshot'", tail.Seq).Order("seq DESC").First(&row).Error; err != nil {
		return nil, err
	}
	var snap record
	if err := json.Unmarshal([]byte(row.Data), &snap); err != nil {
		return nil, err
	}
	g := snap.Goal
	if g == nil || g.ID != e.ID {
		return nil, errors.New("goal event does not match snapshot")
	}
	p := e.Progress
	g.LastCheck = p.LastCheck
	g.Failures = p.Failures
	g.Status, g.Reason, g.Rounds, g.TotalRounds, g.Stalls, g.TokensUsed, g.UpdatedAt = p.Status, p.Reason, p.Rounds, p.TotalRounds, p.Stalls, p.TokensUsed, p.UpdatedAt
	return g, nil
}
func version(g *State) int64 {
	now := time.Now().UnixMilli()
	if g != nil && now <= g.UpdatedAt {
		return g.UpdatedAt + 1
	}
	return now
}
func appendRecord(db *gorm.DB, sid string, r record) error {
	return session.Append(db, sid, session.Entry{Type: "goal", Data: r})
}

func (s Store) Apply(db *gorm.DB, sid string, c Command, reason string) (*State, error) {
	var out *State
	err := db.Transaction(func(tx *gorm.DB) error {
		g, err := Latest(tx, sid)
		if err != nil {
			return err
		}
		v := version(g)
		changed := false
		if g != nil && g.Status == "active" && g.Boot != s.Boot {
			g.Status = "paused"
			g.Reason = "Process restarted"
			g.Boot = s.Boot
			changed = true
		}
		switch c.Action {
		case "status":
		case "set":
			if g != nil && g.Status != "complete" && !c.Replace {
				return fmt.Errorf("%w: use --replace to replace an unfinished goal", ErrConflict)
			}
			g = &State{ID: rand.Text(), Objective: c.Objective, Status: "active", Model: c.Model, TokenBudget: c.TokenBudget, Boot: s.Boot, MaxRounds: s.MaxRounds}
			changed = true
		case "pause":
			if g == nil || g.Status != "active" {
				return ErrConflict
			}
			g.Status = "paused"
			if reason == "" {
				reason = "Paused by user"
			}
			g.Reason = reason
			changed = true
		case "resume":
			if g == nil || g.Status != "paused" || (g.TokenBudget > 0 && g.TokensUsed >= g.TokenBudget) {
				return ErrConflict
			}
			g.Status = "active"
			g.Boot = s.Boot
			g.Rounds = 0
			g.TotalRounds = 0
			g.Stalls = 0
			g.LastCheck = nil
			g.Failures = 0
			g.Reason = ""
			changed = true
		case "clear":
			changed = g != nil
			g = nil
		default:
			return fmt.Errorf("unknown goal action: %s", c.Action)
		}
		if changed {
			if g != nil {
				g.UpdatedAt = v
			}
			if err := appendRecord(tx, sid, record{Kind: "snapshot", Goal: g}); err != nil {
				return err
			}
		}
		out = g
		return nil
	})
	return out, err
}

// Save rejects results evaluated against a different goal generation.
func (s Store) Save(db *gorm.DB, sid string, was, next *State) error {
	return db.Transaction(func(tx *gorm.DB) error {
		g, err := Latest(tx, sid)
		if err != nil {
			return err
		}
		if g == nil || was == nil || g.ID != was.ID || (next != nil && g.ID != next.ID) || g.UpdatedAt != was.UpdatedAt || g.Status != "active" || g.Boot != s.Boot {
			return ErrConflict
		}
		if next == nil {
			return appendRecord(tx, sid, record{Kind: "snapshot"})
		}
		next.UpdatedAt = version(g)
		// Settlement is authoritative even if the caller reviewed an older usage total.
		next.TokensUsed = g.TokensUsed
		return appendProgress(tx, sid, next)
	})
}

// ChargeWork runs in the transaction that appends the assistant message. A pause
// invalidates its verdict, not its bill; clear and replacement never inherit it.
// UpdatedAt is the control version, so recording usage alone must not bump it.
func ChargeWork(tx *gorm.DB, sid, id string, tokens int64) error {
	g, err := Latest(tx, sid)
	if err != nil || g == nil || g.ID != id {
		return err
	}
	g.TokensUsed += tokens
	return appendProgress(tx, sid, g)
}
func appendProgress(tx *gorm.DB, sid string, g *State) error {
	return appendRecord(tx, sid, record{Kind: "event", ID: g.ID, Progress: &progress{Failures: g.Failures, LastCheck: g.LastCheck, Status: g.Status, Reason: g.Reason, Rounds: g.Rounds, TotalRounds: g.TotalRounds, Stalls: g.Stalls, TokensUsed: g.TokensUsed, UpdatedAt: g.UpdatedAt}})
}
