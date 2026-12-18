package contractimpl

import (
	"context"
	"errors"
	"strings"
	"sync"

	"gorm.io/gorm"

	"github.com/PaienNate/pineagent/redact"

	"auth/api/contract"
	"auth/internal/workspace/sshbox"
	"auth/model"
)

func newSSHManager(d Deps) *sshbox.Manager {
	wdb, _ := d.db()
	rdb, _ := d.rdb()
	syncSSHSecrets(rdb)
	return sshbox.NewManager(sshbox.Options{
		Store: model.NewSSHStore(wdb, rdb),
	})
}

func syncSSHSecrets(db *gorm.DB) {
	if db == nil {
		return
	}
	var hosts []model.SSHHostModel
	if err := db.Find(&hosts).Error; err != nil {
		return
	}
	entries := make([]redact.SecretEntry, 0, len(hosts)*2)
	for _, h := range hosts {
		label := strings.TrimSpace(h.Name)
		if label == "" {
			label = h.ID
		}
		if len(h.Password) >= 6 {
			entries = append(entries, redact.SecretEntry{Name: "SSH_PASS_" + label, Value: h.Password})
		}
		if len(h.Passphrase) >= 6 {
			entries = append(entries, redact.SecretEntry{Name: "SSH_PASSPHRASE_" + label, Value: h.Passphrase})
		}
		if len(h.ProxyPass) >= 6 {
			entries = append(entries, redact.SecretEntry{Name: "SSH_PROXY_PASS_" + label, Value: h.ProxyPass})
		}
		if len(h.PrivateKey) >= 32 {
			entries = append(entries, redact.SecretEntry{Name: "SSH_KEY_" + label, Value: h.PrivateKey})
		}
	}
	redact.Default().SetSource("ssh", entries)
}

type sshMetricsSampleCache struct {
	mu   sync.Mutex
	prev map[string]sshbox.RawMetricsSample
}

func newSSHMetricsSampleCache() *sshMetricsSampleCache {
	return &sshMetricsSampleCache{
		prev: make(map[string]sshbox.RawMetricsSample),
	}
}

func (c *sshMetricsSampleCache) get(hostID string) *sshbox.RawMetricsSample {
	if c == nil {
		return nil
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if s, ok := c.prev[hostID]; ok && s.Valid {
		cp := s
		return &cp
	}
	return nil
}

func (c *sshMetricsSampleCache) set(hostID string, s sshbox.RawMetricsSample) {
	if c == nil || !s.Valid {
		return
	}
	c.mu.Lock()
	c.prev[hostID] = s
	c.mu.Unlock()
}

func mapSSHError(err error) error {
	if err == nil {
		return nil
	}
	switch {
	case errors.Is(err, sshbox.ErrNotFound):
		return humaNotFound(err.Error())
	case errors.Is(err, sshbox.ErrInvalidInput), errors.Is(err, sshbox.ErrProxyCycle):
		return humaBadRequest(err.Error())
	case errors.Is(err, sshbox.ErrStoreNotReady):
		return humaUnavailable()
	default:
		return humaBadRequest(err.Error())
	}
}

func sshFolderToContract(f sshbox.Folder) contract.SSHFolder {
	return contract.SSHFolder{
		ID:        f.ID,
		Name:      f.Name,
		ParentID:  f.ParentID,
		SortOrder: f.SortOrder,
		CreatedAt: float64(f.CreatedAt),
		UpdatedAt: float64(f.UpdatedAt),
	}
}

func sshHostToContract(h sshbox.HostView) contract.SSHHost {
	return contract.SSHHost{
		ID:              h.ID,
		FolderID:        h.FolderID,
		Name:            h.Name,
		Host:            h.Host,
		Port:            h.Port,
		Username:        h.Username,
		AuthType:        string(h.AuthType),
		HasPassword:     h.HasPassword,
		HasPrivateKey:   h.HasPrivateKey,
		HasPassphrase:   h.HasPassphrase,
		ProxyType:       string(h.ProxyType),
		ProxyHost:       h.ProxyHost,
		ProxyPort:       h.ProxyPort,
		ProxyUser:       h.ProxyUser,
		HasProxyPass:    h.HasProxyPass,
		JumpHostID:      h.JumpHostID,
		Note:            h.Note,
		AIPolicy:        string(h.AIPolicy),
		HostFingerprint: h.HostFingerprint,
		LastConnectedAt: float64(h.LastConnectedAt),
		CreatedAt:       float64(h.CreatedAt),
		UpdatedAt:       float64(h.UpdatedAt),
		Connected:       h.Connected,
	}
}

func sshHostInputFromContract(b contract.SSHHostUpsertBody) sshbox.HostInput {
	return sshbox.HostInput{
		FolderID:        b.FolderID,
		Name:            b.Name,
		Host:            b.Host,
		Port:            b.Port,
		Username:        b.Username,
		AuthType:        sshbox.AuthType(b.AuthType),
		Password:        b.Password,
		ClearPassword:   b.ClearPassword,
		PrivateKey:      b.PrivateKey,
		ClearPrivateKey: b.ClearPrivateKey,
		Passphrase:      b.Passphrase,
		ClearPassphrase: b.ClearPassphrase,
		ProxyType:       sshbox.ProxyType(b.ProxyType),
		ProxyHost:       b.ProxyHost,
		ProxyPort:       b.ProxyPort,
		ProxyUser:       b.ProxyUser,
		ProxyPass:       b.ProxyPass,
		ClearProxyPass:  b.ClearProxyPass,
		JumpHostID:      b.JumpHostID,
		Note:            b.Note,
		AIPolicy:        sshbox.AIPolicy(b.AIPolicy),
		ResetHostKey:    b.ResetHostKey,
	}
}

func sshShellToContract(s sshbox.ShellSnapshot) contract.SSHShell {
	return contract.SSHShell{
		ID:        s.ID,
		HostID:    s.HostID,
		HostName:  s.HostName,
		Title:     s.Title,
		Cols:      s.Cols,
		Rows:      s.Rows,
		CWD:       s.CWD,
		Status:    string(s.Status),
		ExitCode:  s.ExitCode,
		CreatedAt: float64(s.CreatedAt),
	}
}

func sshMetricsToContract(m sshbox.Metrics) contract.SSHMetrics {
	procs := make([]contract.SSHProcess, 0, len(m.Processes))
	for _, p := range m.Processes {
		procs = append(procs, contract.SSHProcess{
			PID:        p.PID,
			User:       p.User,
			CPUPercent: p.CPUPercent,
			MemPercent: p.MemPercent,
			RSSBytes:   float64(p.RSSBytes),
			Command:    p.Command,
		})
	}
	return contract.SSHMetrics{
		Timestamp:        float64(m.Timestamp),
		LatencyMS:        float64(m.LatencyMS),
		Hostname:         m.Hostname,
		OS:               m.OS,
		UptimeSec:        float64(m.UptimeSec),
		Load1:            m.Load1,
		Load5:            m.Load5,
		Load15:           m.Load15,
		CPUPercent:       m.CPUPercent,
		CPUCores:         m.CPUCores,
		MemTotalBytes:    float64(m.MemTotalBytes),
		MemUsedBytes:     float64(m.MemUsedBytes),
		SwapTotalBytes:   float64(m.SwapTotalBytes),
		SwapUsedBytes:    float64(m.SwapUsedBytes),
		DiskMount:        m.DiskMount,
		DiskTotalBytes:   float64(m.DiskTotalBytes),
		DiskUsedBytes:    float64(m.DiskUsedBytes),
		NetRxBytesPerSec: m.NetRxBytesPerSec,
		NetTxBytesPerSec: m.NetTxBytesPerSec,
		Processes:        procs,
	}
}

func (d Deps) sshFolderList(ctx context.Context) (any, error) {
	if d.SSH == nil {
		return nil, humaUnavailable()
	}
	list, err := d.SSH.ListFolders(ctx)
	if err != nil {
		return nil, mapSSHError(err)
	}
	out := &contract.SSHFolderListResponse{}
	out.Body.Data = make([]contract.SSHFolder, 0, len(list))
	for _, f := range list {
		out.Body.Data = append(out.Body.Data, sshFolderToContract(f))
	}
	return out, nil
}

func (d Deps) sshFolderCreate(ctx context.Context, req *contract.SSHFolderCreateRequest) (any, error) {
	if d.SSH == nil {
		return nil, humaUnavailable()
	}
	f, err := d.SSH.CreateFolder(ctx, req.Body.Name, req.Body.ParentID, req.Body.SortOrder)
	if err != nil {
		return nil, mapSSHError(err)
	}
	out := &contract.SSHFolderCreateResponse{}
	out.Body.Data = sshFolderToContract(f)
	return out, nil
}

func (d Deps) sshFolderUpdate(ctx context.Context, req *contract.SSHFolderUpdateRequest) (any, error) {
	if d.SSH == nil {
		return nil, humaUnavailable()
	}
	f, err := d.SSH.UpdateFolder(ctx, req.ID, req.Body.Name, req.Body.ParentID, req.Body.SortOrder)
	if err != nil {
		return nil, mapSSHError(err)
	}
	out := &contract.SSHFolderUpdateResponse{}
	out.Body.Data = sshFolderToContract(f)
	return out, nil
}

func (d Deps) sshFolderDelete(ctx context.Context, req *contract.SSHFolderDeleteRequest) (any, error) {
	if d.SSH == nil {
		return nil, humaUnavailable()
	}
	if err := d.SSH.DeleteFolder(ctx, req.ID); err != nil {
		return nil, mapSSHError(err)
	}
	return &contract.SSHFolderDeleteResponse{}, nil
}

func (d Deps) sshHostList(ctx context.Context) (any, error) {
	if d.SSH == nil {
		return nil, humaUnavailable()
	}
	list, err := d.SSH.ListHosts(ctx)
	if err != nil {
		return nil, mapSSHError(err)
	}
	out := &contract.SSHHostListResponse{}
	out.Body.Data = make([]contract.SSHHost, 0, len(list))
	for _, h := range list {
		out.Body.Data = append(out.Body.Data, sshHostToContract(h))
	}
	return out, nil
}

func (d Deps) sshHostCreate(ctx context.Context, req *contract.SSHHostCreateRequest) (any, error) {
	if d.SSH == nil {
		return nil, humaUnavailable()
	}
	h, err := d.SSH.CreateHost(ctx, sshHostInputFromContract(req.Body))
	if err != nil {
		return nil, mapSSHError(err)
	}
	if rdb, dbErr := d.rdb(); dbErr == nil {
		syncSSHSecrets(rdb)
	}
	out := &contract.SSHHostCreateResponse{}
	out.Body.Data = sshHostToContract(h)
	return out, nil
}

func (d Deps) sshHostUpdate(ctx context.Context, req *contract.SSHHostUpdateRequest) (any, error) {
	if d.SSH == nil {
		return nil, humaUnavailable()
	}
	h, err := d.SSH.UpdateHost(ctx, req.ID, sshHostInputFromContract(req.Body))
	if err != nil {
		return nil, mapSSHError(err)
	}
	if rdb, dbErr := d.rdb(); dbErr == nil {
		syncSSHSecrets(rdb)
	}
	out := &contract.SSHHostUpdateResponse{}
	out.Body.Data = sshHostToContract(h)
	return out, nil
}

func (d Deps) sshHostDelete(ctx context.Context, req *contract.SSHHostDeleteRequest) (any, error) {
	if d.SSH == nil {
		return nil, humaUnavailable()
	}
	if err := d.SSH.DeleteHost(ctx, req.ID); err != nil {
		return nil, mapSSHError(err)
	}
	if rdb, dbErr := d.rdb(); dbErr == nil {
		syncSSHSecrets(rdb)
	}
	return &contract.SSHHostDeleteResponse{}, nil
}

func (d Deps) sshHostTest(ctx context.Context, req *contract.SSHHostTestRequest) (any, error) {
	if d.SSH == nil {
		return nil, humaUnavailable()
	}
	var draft *sshbox.HostInput
	if req.Body.Draft != nil {
		converted := sshHostInputFromContract(*req.Body.Draft)
		draft = &converted
	}
	res := d.SSH.TestConnection(ctx, req.Body.HostID, draft)
	out := &contract.SSHHostTestResponse{}
	out.Body.Data = contract.SSHTestResult{
		OK:            res.OK,
		LatencyMS:     float64(res.LatencyMS),
		ServerVersion: res.ServerVersion,
		Fingerprint:   res.Fingerprint,
		Error:         res.Error,
	}
	return out, nil
}

func (d Deps) sshHostImportConfig(ctx context.Context, req *contract.SSHHostImportConfigRequest) (any, error) {
	if d.SSH == nil {
		return nil, humaUnavailable()
	}
	imported, err := d.SSH.ImportLocalConfig(ctx, req.Body.ConfigPath, req.Body.FolderID)
	if err != nil {
		return nil, mapSSHError(err)
	}
	if rdb, dbErr := d.rdb(); dbErr == nil {
		syncSSHSecrets(rdb)
	}
	out := &contract.SSHHostImportConfigResponse{}
	out.Body.Data = make([]contract.SSHHost, 0, len(imported))
	for _, h := range imported {
		out.Body.Data = append(out.Body.Data, sshHostToContract(h))
	}
	return out, nil
}

func (d Deps) sshHostMetrics(ctx context.Context, req *contract.SSHHostMetricsRequest) (any, error) {
	if d.SSH == nil {
		return nil, humaUnavailable()
	}
	prev := d.SSHMetricsCache.get(req.ID)
	metrics, raw, err := d.SSH.SampleMetrics(ctx, req.ID, prev)
	if err != nil {
		return nil, mapSSHError(err)
	}
	d.SSHMetricsCache.set(req.ID, raw)
	out := &contract.SSHHostMetricsResponse{}
	out.Body.Data = sshMetricsToContract(metrics)
	return out, nil
}

func (d Deps) sshShellList() (any, error) {
	if d.SSH == nil {
		return nil, humaUnavailable()
	}
	list := d.SSH.ListShells()
	out := &contract.SSHShellListResponse{}
	out.Body.Data = make([]contract.SSHShell, 0, len(list))
	for _, s := range list {
		out.Body.Data = append(out.Body.Data, sshShellToContract(s))
	}
	return out, nil
}

func (d Deps) sshShellCreate(ctx context.Context, req *contract.SSHShellCreateRequest) (any, error) {
	if d.SSH == nil {
		return nil, humaUnavailable()
	}
	sess, err := d.SSH.OpenShell(ctx, req.Body.HostID, req.Body.Cols, req.Body.Rows)
	if err != nil {
		return nil, mapSSHError(err)
	}
	out := &contract.SSHShellCreateResponse{}
	out.Body.Data = sshShellToContract(sess.Snapshot())
	return out, nil
}

func (d Deps) sshShellDelete(req *contract.SSHShellDeleteRequest) (any, error) {
	if d.SSH == nil {
		return nil, humaUnavailable()
	}
	if err := d.SSH.CloseShell(req.ID); err != nil && !errors.Is(err, sshbox.ErrNotFound) {
		return nil, mapSSHError(err)
	}
	return &contract.SSHShellDeleteResponse{}, nil
}

func (d Deps) sshSFTPList(ctx context.Context, req *contract.SSHSFTPListRequest) (any, error) {
	if d.SSH == nil {
		return nil, humaUnavailable()
	}
	listing, err := d.SSH.ListDir(ctx, req.ID, req.Path)
	if err != nil {
		return nil, mapSSHError(err)
	}
	out := &contract.SSHSFTPListResponse{}
	out.Body.Path = listing.Path
	out.Body.Parent = listing.Parent
	out.Body.Home = listing.Home
	out.Body.Data = make([]contract.SSHSFTPEntry, 0, len(listing.Entries))
	for _, e := range listing.Entries {
		out.Body.Data = append(out.Body.Data, contract.SSHSFTPEntry{
			Name:        e.Name,
			Path:        e.Path,
			IsDir:       e.IsDir,
			IsSymlink:   e.IsSymlink,
			Size:        float64(e.Size),
			ModTime:     float64(e.ModTime),
			Mode:        e.Mode,
			Permissions: int(e.Permissions),
			Owner:       e.Owner,
			Group:       e.Group,
			UID:         int(e.UID),
			GID:         int(e.GID),
		})
	}
	return out, nil
}

func (d Deps) sshSFTPMkdir(ctx context.Context, req *contract.SSHSFTPMkdirRequest) (any, error) {
	if d.SSH == nil {
		return nil, humaUnavailable()
	}
	if err := d.SSH.Mkdir(ctx, req.ID, req.Body.Path); err != nil {
		return nil, mapSSHError(err)
	}
	return &contract.SSHSFTPMkdirResponse{}, nil
}

func (d Deps) sshSFTPRename(ctx context.Context, req *contract.SSHSFTPRenameRequest) (any, error) {
	if d.SSH == nil {
		return nil, humaUnavailable()
	}
	if err := d.SSH.Rename(ctx, req.ID, req.Body.OldPath, req.Body.NewPath); err != nil {
		return nil, mapSSHError(err)
	}
	return &contract.SSHSFTPRenameResponse{}, nil
}

func (d Deps) sshSFTPDelete(ctx context.Context, req *contract.SSHSFTPDeleteRequest) (any, error) {
	if d.SSH == nil {
		return nil, humaUnavailable()
	}
	if err := d.SSH.Remove(ctx, req.ID, req.Body.Path); err != nil {
		return nil, mapSSHError(err)
	}
	return &contract.SSHSFTPDeleteResponse{}, nil
}

func (d Deps) sshSFTPRead(ctx context.Context, req *contract.SSHSFTPReadRequest) (any, error) {
	if d.SSH == nil {
		return nil, humaUnavailable()
	}
	data, truncated, err := d.SSH.ReadFile(ctx, req.ID, req.Path, 2*1024*1024)
	if err != nil {
		return nil, mapSSHError(err)
	}
	out := &contract.SSHSFTPReadResponse{}
	out.Body.Path = req.Path
	out.Body.Content = string(data)
	out.Body.Truncated = truncated
	return out, nil
}

func (d Deps) sshSFTPWrite(ctx context.Context, req *contract.SSHSFTPWriteRequest) (any, error) {
	if d.SSH == nil {
		return nil, humaUnavailable()
	}
	n, err := d.SSH.WriteFile(ctx, req.ID, req.Body.Path, strings.NewReader(req.Body.Content))
	if err != nil {
		return nil, mapSSHError(err)
	}
	out := &contract.SSHSFTPWriteResponse{}
	out.Body.Path = req.Body.Path
	out.Body.Bytes = float64(n)
	return out, nil
}
