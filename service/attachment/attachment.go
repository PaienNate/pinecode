package attachment

import (
	"fmt"

	"auth/model"
	"auth/utils"
)

type CreateParams struct {
	ID            string
	Hash          string
	Filename      string
	Size          int64
	UserID        string
	RootID        string
	RootIDType    string
	ParentID      string
	ParentIDType  string
	Converted     string
	Extra         string
	Note          string
	Note2         string
	IsTemp        bool
	CreatorName   string
	CreatorAvatar string
}

func Create(params *CreateParams) (*model.Attachment, error) {
	if params.ID == "" {
		params.ID = utils.NewID()
	}

	att := &model.Attachment{
		ID:            params.ID,
		Hash:          params.Hash,
		Filename:      params.Filename,
		Size:          params.Size,
		UserID:        params.UserID,
		RootID:        params.RootID,
		RootIDType:    params.RootIDType,
		ParentID:      params.ParentID,
		ParentIDType:  params.ParentIDType,
		Converted:     params.Converted,
		Extra:         params.Extra,
		Note:          params.Note,
		Note2:         params.Note2,
		IsTemp:        params.IsTemp,
		CreatorName:   params.CreatorName,
		CreatorAvatar: params.CreatorAvatar,
	}

	if err := model.AttachmentCreate(att); err != nil {
		return nil, fmt.Errorf("创建附件记录失败: %w", err)
	}
	return att, nil
}

func GetByID(userID, id string) (*model.Attachment, error) {
	return model.AttachmentGetByID(userID, id)
}

type ConfirmParams struct {
	RootID       string
	RootIDType   string
	ParentID     string
	ParentIDType string
	Extra        *string
	Note         *string
	Note2        *string
	IsTemp       *bool
}

func updateAttachments(userID string, ids []string, updates map[string]interface{}) error {
	return model.AttachmentUpdateByIDs(userID, ids, updates)
}

func SetConfirm(userID string, ids []string, params *ConfirmParams) error {
	if len(ids) == 0 {
		return nil
	}

	updates := map[string]interface{}{}
	if params.RootID != "" {
		updates["root_id"] = params.RootID
	}
	if params.RootIDType != "" {
		updates["root_id_type"] = params.RootIDType
	}
	if params.ParentID != "" {
		updates["parent_id"] = params.ParentID
	}
	if params.ParentIDType != "" {
		updates["parent_id_type"] = params.ParentIDType
	}
	if params.Extra != nil {
		updates["extra"] = *params.Extra
	}
	if params.Note != nil {
		updates["note"] = *params.Note
	}
	if params.Note2 != nil {
		updates["note2"] = *params.Note2
	}
	if params.IsTemp != nil {
		updates["is_temp"] = *params.IsTemp
	}
	return updateAttachments(userID, ids, updates)
}

func SetNote(userID string, ids []string, note string) error {
	return updateAttachments(userID, ids, map[string]interface{}{"note": note})
}

func SetNote2(userID string, ids []string, note2 string) error {
	return updateAttachments(userID, ids, map[string]interface{}{"note2": note2})
}

func SetExtra(userID string, ids []string, extra string) error {
	return updateAttachments(userID, ids, map[string]interface{}{"extra": extra})
}

func DeleteByIDs(userID string, ids []string) (int64, error) {
	return model.AttachmentDeleteByIDs(userID, ids)
}

type ListResult struct {
	Items []*model.Attachment
	Total int64
	Page  int
	Size  int
}

func ListByUserID(userID string, page, size int) (*ListResult, error) {
	items, total, err := model.AttachmentListByUserID(userID, page, size)
	if err != nil {
		return nil, err
	}
	return &ListResult{Items: items, Total: total, Page: page, Size: size}, nil
}

func ListByIDs(userID string, ids []string) ([]*model.Attachment, error) {
	return model.AttachmentListByIDs(userID, ids)
}

func ListByParentIDEx(userID, parentIDType, parentID, note, note2 string) ([]*model.Attachment, error) {
	return model.AttachmentListByParentIDEx(userID, parentIDType, parentID, note, note2)
}

func ListByRootIDEx(userID, rootIDType, rootID, note, note2 string) ([]*model.Attachment, error) {
	return model.AttachmentListByRootIDEx(userID, rootIDType, rootID, note, note2)
}
