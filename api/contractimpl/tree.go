package contractimpl

import (
	"encoding/json"
	"strings"
	"time"

	"github.com/danielgtaylor/huma/v2"
	"gorm.io/gorm"

	"auth/api/contract"
	"auth/internal/llm"
	"auth/internal/workspace/hashline"
	"auth/model"
)

func currentLeaf(tx *gorm.DB, row *model.SessionModel) (string, error) {
	if row.LeafID != nil {
		return *row.LeafID, nil
	}
	var last model.SessionEntryModel
	err := tx.Select("id").Where("session_id=?", row.ID).Order("seq DESC").Limit(1).Find(&last).Error
	return last.ID, err
}
func (d Deps) treeGet(req *contract.SessionTreeRequest) (any, error) {
	db, err := d.rdb()
	if err != nil {
		return nil, err
	}
	id := string(req.SessionID)
	out := &contract.SessionTreeResponse{}
	err = db.Transaction(func(tx *gorm.DB) error {
		row, err := d.sessionAt(tx, id)
		if err != nil {
			return err
		}
		out.Body.LeafID, err = currentLeaf(tx, row)
		if err != nil {
			return err
		}
		var entries []model.SessionEntryModel
		if err := tx.Where("session_id=?", id).Order("seq").Find(&entries).Error; err != nil {
			return err
		}
		out.Body.Nodes = make([]contract.TreeNode, 0, len(entries))
		for _, e := range entries {
			if e.Type == prewalkEntryType || e.Type == "plan_approved" {
				continue
			}
			n := contract.TreeNode{ID: e.ID, ParentID: e.ParentID, Kind: e.Type}
			var payload map[string]any
			if e.Data != "" {
				_ = json.Unmarshal([]byte(e.Data), &payload)
			}
			switch e.Type {
			case "message":
				if payload == nil {
					continue
				}
				role := stringOf(payload["role"])
				if role == "toolResult" || role == "tool_result" {
					continue
				}
				n.Kind = role
				n.MessageID = string(messageID(e.ID))
				rawText := ""
				if role == "user" {
					if pp, ok := payload["promptPayload"].(map[string]any); ok {
						if meta, ok := pp["metadata"].(map[string]any); ok {
							rawText = stringOf(meta["displayText"])
						}
						if rawText == "" {
							rawText = stringOf(pp["text"])
						}
					}
				}
				if rawText == "" {
					rawText = flattenText(payload["content"])
				}
				text := []rune(strings.TrimSpace(rawText))
				n.Preview = string(text[:min(120, len(text))])
			case "compaction", "compaction_summary":
				text := []rune(strings.TrimSpace(stringOf(payload["summary"])))
				n.Preview = string(text[:min(120, len(text))])
			case "bash_execution", "bashExecution":
				text := []rune(strings.TrimSpace(stringOf(payload["command"])))
				n.Preview = string(text[:min(120, len(text))])
			}
			out.Body.Nodes = append(out.Body.Nodes, n)
		}
		return nil
	})
	return out, err
}
func (d Deps) tryExecution(id string) error {
	select {
	case d.Runs.gateFor(id) <- struct{}{}:
		return nil
	default:
		return huma.Error409Conflict("session is running")
	}
}
func (d Deps) treeSelect(req *contract.SessionTreeSelectRequest) (any, error) {
	db, err := d.db()
	if err != nil {
		return nil, err
	}
	id := string(req.SessionID)
	if err := d.tryExecution(id); err != nil {
		return nil, err
	}
	defer d.Runs.release(id)
	d.Runs.admissions.Lock()
	defer d.Runs.admissions.Unlock()
	target := req.Body.EntryID
	err = db.Transaction(func(tx *gorm.DB) error {
		row, err := d.sessionAt(tx, id)
		if err != nil {
			return err
		}
		leaf, err := currentLeaf(tx, row)
		if err != nil {
			return err
		}
		if leaf != req.Body.ExpectedLeaf || row.RevertMessageID != "" {
			return huma.Error409Conflict("session position has changed")
		}
		var count int64
		if err := tx.Model(&model.SessionInboxModel{}).Where("session_id=? AND status=?", id, model.SessionInboxPending).Count(&count).Error; err != nil {
			return err
		}
		if count > 0 {
			return huma.Error409Conflict("session has pending input")
		}
		if target != "" {
			if err := tx.Model(&model.SessionEntryModel{}).Where("session_id=? AND id=?", id, target).Count(&count).Error; err != nil {
				return err
			}
			if count == 0 {
				return humaNotFound("unknown session node")
			}
		}
		return tx.Model(row).Updates(map[string]any{"leaf_id": target, "time_updated": time.Now().UnixMilli()}).Error
	})
	if err != nil {
		return nil, err
	}
	hashline.Forget(id)
	llm.ForgetACPConversation(id)
	switchACPBranchBinding(db, id, target)
	d.Runs.forgetPrewalk(id)
	contract.PublishTypedEvent("session.tree.selected", map[string]any{"sessionID": id, "leafID": target})
	return &contract.SessionTreeSelectResponse{}, nil
}
