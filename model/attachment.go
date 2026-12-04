package model

import (
	"strconv"
	"time"

	gonanoid "github.com/matoous/go-nanoid/v2"
	"gorm.io/gorm"
)

type Attachment struct {
	ID        string         `gorm:"primary_key" json:"id"`
	CreatedAt time.Time      `json:"createdAt"`
	UpdatedAt time.Time      `json:"updatedAt"`
	DeletedAt gorm.DeletedAt `gorm:"index" json:"deletedAt"`

	Hash     string `gorm:"index;not null" json:"hash"`
	Filename string `gorm:"not null" json:"filename"`
	Size     int64  `gorm:"index;not null" json:"size"`
	UserID   string `gorm:"index" json:"userId"`

	RootID       string `json:"rootId,omitempty" gorm:"index"`
	RootIDType   string `json:"rootIdType,omitempty"`
	ParentID     string `json:"parentId,omitempty" gorm:"index"`
	ParentIDType string `json:"parentIdType,omitempty"`

	Converted string `json:"converted,omitempty" gorm:"not null;default:''"`
	Extra     string `json:"extra,omitempty" gorm:"not null;default:''"`
	Note      string `json:"note,omitempty" gorm:"not null;default:''"`
	Note2     string `json:"note2,omitempty" gorm:"not null;default:''"`
	IsTemp    bool   `json:"isTemp,omitempty" gorm:"not null;default:true;index"`

	CreatorName   string `json:"creatorName,omitempty"`
	CreatorAvatar string `json:"creatorAvatar,omitempty"`
}

func (*Attachment) TableName() string {
	return "auth_attachments"
}

func (a *Attachment) GetRealFilename() string {
	return a.Hash + "_" + strconv.FormatInt(a.Size, 10)
}

func AttachmentCreate(at *Attachment) error {
	if at.ID == "" {
		at.ID = gonanoid.Must()
	}
	return db.Create(at).Error
}

func AttachmentGetByID(userID, id string) (*Attachment, error) {
	var att Attachment
	if err := db.Where("user_id = ? AND id = ?", userID, id).First(&att).Error; err != nil {
		return nil, err
	}
	return &att, nil
}

func AttachmentGetByHashSize(userID, hash string, size int64) error {
	return db.Where("user_id = ? AND hash = ? AND size = ?", userID, hash, size).First(&Attachment{}).Error
}

func AttachmentDeleteByIDs(userID string, ids []string) (int64, error) {
	result := db.Where("user_id = ? AND id IN ?", userID, ids).Delete(&Attachment{})
	return result.RowsAffected, result.Error
}

func AttachmentUpdateByIDs(userID string, ids []string, updates map[string]interface{}) error {
	if len(ids) == 0 || len(updates) == 0 {
		return nil
	}
	return db.Model(&Attachment{}).Where("user_id = ? AND id IN ?", userID, ids).Updates(updates).Error
}

func AttachmentListByUserID(userID string, page, size int) ([]*Attachment, int64, error) {
	var items []*Attachment
	var total int64

	query := db.Where("user_id = ?", userID)
	if err := query.Model(&Attachment{}).Count(&total).Error; err != nil {
		return nil, 0, err
	}
	if err := query.Order("created_at DESC").Offset((page - 1) * size).Limit(size).Find(&items).Error; err != nil {
		return nil, 0, err
	}

	return items, total, nil
}

func AttachmentListByIDs(userID string, ids []string) ([]*Attachment, error) {
	if len(ids) == 0 {
		return []*Attachment{}, nil
	}
	var items []*Attachment
	if err := db.Where("user_id = ? AND id IN ?", userID, ids).Find(&items).Error; err != nil {
		return nil, err
	}
	return items, nil
}

func AttachmentListByParentIDEx(userID, parentIDType, parentID, note, note2 string) ([]*Attachment, error) {
	return attachmentListByRelation(userID, "parent_id", "parent_id_type", parentID, parentIDType, note, note2)
}

func AttachmentListByRootIDEx(userID, rootIDType, rootID, note, note2 string) ([]*Attachment, error) {
	return attachmentListByRelation(userID, "root_id", "root_id_type", rootID, rootIDType, note, note2)
}

func attachmentListByRelation(userID, idColumn, typeColumn, idValue, typeValue, note, note2 string) ([]*Attachment, error) {
	var items []*Attachment
	query := db.Where("user_id = ? AND "+idColumn+" = ?", userID, idValue)
	if typeValue != "" {
		query = query.Where(typeColumn+" = ?", typeValue)
	}
	if note != "" {
		query = query.Where("note = ?", note)
	}
	if note2 != "" {
		query = query.Where("note2 = ?", note2)
	}
	if err := query.Find(&items).Error; err != nil {
		return nil, err
	}
	return items, nil
}
