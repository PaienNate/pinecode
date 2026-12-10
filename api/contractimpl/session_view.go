package contractimpl

import (
	"time"

	"auth/api/contract"
	"auth/model"
)

// sessionView advances a session's viewed watermark.
//
// The client reports the idle transition it has seen. The watermark only moves
// forwards, so a delayed report cannot un-read a turn that already arrived.
//
// This is what clears the unread mark: the sidebar compares a session's idle
// time with this watermark, and a watermark of zero is older than every turn, so
// without this handler the mark never goes away.
func (d Deps) sessionView(in any) (any, error) {
	req, ok := in.(*contract.SessionViewRequest)
	if !ok {
		return nil, humaBadRequest("invalid session view request")
	}

	db, err := d.db()
	if err != nil {
		return nil, err
	}

	sessionID := string(req.SessionID)
	if err := requireSession(db, sessionID); err != nil {
		return nil, err
	}
	viewed := int64(req.Body.Idle)
	if viewed <= 0 {
		viewed = time.Now().UnixMilli()
	}

	// The condition, rather than a plain update, keeps the watermark monotonic
	// even when two clients report different points of the same turn.
	if err := db.Model(&model.SessionModel{}).
		Where("id = ? AND time_viewed < ?", sessionID, viewed).
		Update("time_viewed", viewed).Error; err != nil {
		return nil, err
	}

	contract.PublishTypedEvent("session.viewed", map[string]any{
		"sessionID": sessionID,
		"viewed":    viewed,
	})

	return &contract.SessionViewResponse{}, nil
}
