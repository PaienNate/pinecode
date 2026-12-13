package model

import (
	"context"
	"errors"

	"gorm.io/gorm"

	"auth/internal/workspace/sshbox"
)

// SSHFolderModel persists one folder node in the SSH Sessions tree.
type SSHFolderModel struct {
	ID        string `gorm:"primaryKey;size:64"                                        json:"id"`
	Name      string `gorm:"size:128;not null"                                         json:"name"`
	ParentID  string `gorm:"size:64;index;not null;default:''"                         json:"parentId"`
	SortOrder int    `gorm:"not null;default:0"                                        json:"sortOrder"`
	CreatedAt int64  `gorm:"column:created_at;autoCreateTime:false;not null;default:0" json:"createdAt"`
	UpdatedAt int64  `gorm:"column:updated_at;autoUpdateTime:false;not null;default:0" json:"updatedAt"`
}

func (SSHFolderModel) TableName() string {
	return "ssh_folders"
}

// SSHHostModel persists one SSH host configuration, including server-side
// credentials (which are never returned to the frontend in plaintext).
type SSHHostModel struct {
	ID              string `gorm:"primaryKey;size:64"                                        json:"id"`
	FolderID        string `gorm:"size:64;index;not null;default:''"                         json:"folderId"`
	Name            string `gorm:"size:128;not null"                                         json:"name"`
	Host            string `gorm:"size:255;not null"                                         json:"host"`
	Port            int    `gorm:"not null;default:22"                                       json:"port"`
	Username        string `gorm:"size:128;not null;default:'root'"                          json:"username"`
	AuthType        string `gorm:"size:32;not null;default:'password'"                       json:"authType"`
	Password        string `gorm:"type:text;not null;default:''"                             json:"-"`
	PrivateKey      string `gorm:"type:text;not null;default:''"                             json:"-"`
	Passphrase      string `gorm:"type:text;not null;default:''"                             json:"-"`
	ProxyType       string `gorm:"size:32;not null;default:'none'"                           json:"proxyType"`
	ProxyHost       string `gorm:"size:255;not null;default:''"                              json:"proxyHost"`
	ProxyPort       int    `gorm:"not null;default:0"                                        json:"proxyPort"`
	ProxyUser       string `gorm:"size:128;not null;default:''"                              json:"proxyUser"`
	ProxyPass       string `gorm:"type:text;not null;default:''"                             json:"-"`
	JumpHostID      string `gorm:"size:64;not null;default:''"                               json:"jumpHostId"`
	Note            string `gorm:"type:text;not null;default:''"                             json:"note"`
	AIPolicy        string `gorm:"size:32;not null;default:'ask-write'"                      json:"aiPolicy"`
	HostFingerprint string `gorm:"size:128;not null;default:''"                              json:"hostFingerprint"`
	LastConnectedAt int64  `gorm:"column:last_connected_at;not null;default:0"               json:"lastConnectedAt"`
	CreatedAt       int64  `gorm:"column:created_at;autoCreateTime:false;not null;default:0" json:"createdAt"`
	UpdatedAt       int64  `gorm:"column:updated_at;autoUpdateTime:false;not null;default:0" json:"updatedAt"`
}

func (SSHHostModel) TableName() string {
	return "ssh_hosts"
}

// SSHStore implements sshbox.Store backed by PineCode's SQLite GORM handles.
type SSHStore struct {
	wdb *gorm.DB
	rdb *gorm.DB
}

// NewSSHStore creates a Store using the provided write/read handles, or falls
// back to the process-wide SQLite handles when nil.
func NewSSHStore(wdb, rdb *gorm.DB) *SSHStore {
	return &SSHStore{wdb: wdb, rdb: rdb}
}

func (s *SSHStore) writeDB() (*gorm.DB, error) {
	if s.wdb != nil {
		return s.wdb, nil
	}
	if handle := GetDB(); handle != nil {
		return handle, nil
	}
	return nil, sshbox.ErrStoreNotReady
}

func (s *SSHStore) readDB() (*gorm.DB, error) {
	if s.rdb != nil {
		return s.rdb, nil
	}
	if s.wdb != nil {
		return s.wdb, nil
	}
	if handle := GetReadDB(); handle != nil {
		return handle, nil
	}
	return nil, sshbox.ErrStoreNotReady
}

func (s *SSHStore) ListFolders(ctx context.Context) ([]sshbox.Folder, error) {
	handle, err := s.readDB()
	if err != nil {
		return nil, err
	}
	var rows []SSHFolderModel
	if err := handle.WithContext(ctx).Order("sort_order asc, name asc").Find(&rows).Error; err != nil {
		return nil, err
	}
	out := make([]sshbox.Folder, 0, len(rows))
	for _, r := range rows {
		out = append(out, folderFromModel(r))
	}
	return out, nil
}

func (s *SSHStore) GetFolder(ctx context.Context, id string) (sshbox.Folder, error) {
	handle, err := s.readDB()
	if err != nil {
		return sshbox.Folder{}, err
	}
	var row SSHFolderModel
	if err := handle.WithContext(ctx).Where("id = ?", id).First(&row).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return sshbox.Folder{}, sshbox.ErrNotFound
		}
		return sshbox.Folder{}, err
	}
	return folderFromModel(row), nil
}

func (s *SSHStore) SaveFolder(ctx context.Context, f sshbox.Folder) error {
	handle, err := s.writeDB()
	if err != nil {
		return err
	}
	row := SSHFolderModel{
		ID:        f.ID,
		Name:      f.Name,
		ParentID:  f.ParentID,
		SortOrder: f.SortOrder,
		CreatedAt: f.CreatedAt,
		UpdatedAt: f.UpdatedAt,
	}
	return handle.WithContext(ctx).Save(&row).Error
}

func (s *SSHStore) DeleteFolder(ctx context.Context, id string) error {
	handle, err := s.writeDB()
	if err != nil {
		return err
	}
	return handle.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var cur SSHFolderModel
		if err := tx.Where("id = ?", id).First(&cur).Error; err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return sshbox.ErrNotFound
			}
			return err
		}
		// Promote child folders and hosts to the deleted folder's parent so
		// deleting a folder never orphans or destroys saved hosts.
		if err := tx.Model(&SSHFolderModel{}).Where("parent_id = ?", id).Update("parent_id", cur.ParentID).Error; err != nil {
			return err
		}
		if err := tx.Model(&SSHHostModel{}).Where("folder_id = ?", id).Update("folder_id", cur.ParentID).Error; err != nil {
			return err
		}
		return tx.Delete(&SSHFolderModel{}, "id = ?", id).Error
	})
}

func (s *SSHStore) ListHosts(ctx context.Context) ([]sshbox.Host, error) {
	handle, err := s.readDB()
	if err != nil {
		return nil, err
	}
	var rows []SSHHostModel
	if err := handle.WithContext(ctx).Order("name asc").Find(&rows).Error; err != nil {
		return nil, err
	}
	out := make([]sshbox.Host, 0, len(rows))
	for _, r := range rows {
		out = append(out, hostFromModel(r))
	}
	return out, nil
}

func (s *SSHStore) GetHost(ctx context.Context, id string) (sshbox.Host, error) {
	handle, err := s.readDB()
	if err != nil {
		return sshbox.Host{}, err
	}
	var row SSHHostModel
	if err := handle.WithContext(ctx).Where("id = ?", id).First(&row).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return sshbox.Host{}, sshbox.ErrNotFound
		}
		return sshbox.Host{}, err
	}
	return hostFromModel(row), nil
}

func (s *SSHStore) SaveHost(ctx context.Context, h sshbox.Host) error {
	handle, err := s.writeDB()
	if err != nil {
		return err
	}
	row := SSHHostModel{
		ID:              h.ID,
		FolderID:        h.FolderID,
		Name:            h.Name,
		Host:            h.Host,
		Port:            h.Port,
		Username:        h.Username,
		AuthType:        string(h.AuthType),
		Password:        h.Password,
		PrivateKey:      h.PrivateKey,
		Passphrase:      h.Passphrase,
		ProxyType:       string(h.ProxyType),
		ProxyHost:       h.ProxyHost,
		ProxyPort:       h.ProxyPort,
		ProxyUser:       h.ProxyUser,
		ProxyPass:       h.ProxyPass,
		JumpHostID:      h.JumpHostID,
		Note:            h.Note,
		AIPolicy:        string(h.AIPolicy),
		HostFingerprint: h.HostFingerprint,
		LastConnectedAt: h.LastConnectedAt,
		CreatedAt:       h.CreatedAt,
		UpdatedAt:       h.UpdatedAt,
	}
	return handle.WithContext(ctx).Save(&row).Error
}

func (s *SSHStore) DeleteHost(ctx context.Context, id string) error {
	handle, err := s.writeDB()
	if err != nil {
		return err
	}
	return handle.WithContext(ctx).Delete(&SSHHostModel{}, "id = ?", id).Error
}

func (s *SSHStore) UpdateHostFingerprint(ctx context.Context, id, fingerprint string) error {
	handle, err := s.writeDB()
	if err != nil {
		return err
	}
	return handle.WithContext(ctx).Model(&SSHHostModel{}).Where("id = ?", id).UpdateColumn("host_fingerprint", fingerprint).Error
}

func (s *SSHStore) UpdateHostLastConnected(ctx context.Context, id string, ts int64) error {
	handle, err := s.writeDB()
	if err != nil {
		return err
	}
	return handle.WithContext(ctx).Model(&SSHHostModel{}).Where("id = ?", id).UpdateColumn("last_connected_at", ts).Error
}

func folderFromModel(r SSHFolderModel) sshbox.Folder {
	return sshbox.Folder{
		ID:        r.ID,
		Name:      r.Name,
		ParentID:  r.ParentID,
		SortOrder: r.SortOrder,
		CreatedAt: r.CreatedAt,
		UpdatedAt: r.UpdatedAt,
	}
}

func hostFromModel(r SSHHostModel) sshbox.Host {
	return sshbox.Host{
		ID:              r.ID,
		FolderID:        r.FolderID,
		Name:            r.Name,
		Host:            r.Host,
		Port:            r.Port,
		Username:        r.Username,
		AuthType:        sshbox.AuthType(r.AuthType),
		Password:        r.Password,
		PrivateKey:      r.PrivateKey,
		Passphrase:      r.Passphrase,
		ProxyType:       sshbox.ProxyType(r.ProxyType),
		ProxyHost:       r.ProxyHost,
		ProxyPort:       r.ProxyPort,
		ProxyUser:       r.ProxyUser,
		ProxyPass:       r.ProxyPass,
		JumpHostID:      r.JumpHostID,
		Note:            r.Note,
		AIPolicy:        sshbox.AIPolicy(r.AIPolicy),
		HostFingerprint: r.HostFingerprint,
		LastConnectedAt: r.LastConnectedAt,
		CreatedAt:       r.CreatedAt,
		UpdatedAt:       r.UpdatedAt,
	}
}
