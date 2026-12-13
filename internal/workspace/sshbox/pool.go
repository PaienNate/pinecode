package sshbox

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"strings"
	"sync"
	"time"

	"github.com/pkg/sftp"
	"golang.org/x/crypto/ssh"
)

const (
	defaultDialTimeout      = 15 * time.Second
	defaultIdleTimeout      = 10 * time.Minute
	defaultExecTimeout      = 60 * time.Second
	maxExecOutputBytes      = 256 * 1024
	keepaliveInterval       = 30 * time.Second
	reaperCheckInterval     = 1 * time.Minute
	maxImportConfigKeyBytes = 128 * 1024
)

// Options configures a Manager instance.
type Options struct {
	Store       Store
	OnSecret    func(secret string)
	DialTimeout time.Duration
	IdleTimeout time.Duration
}

type pooledConn struct {
	hostID      string
	client      *ssh.Client
	jumpClients []*ssh.Client
	fingerprint string

	mu       sync.Mutex
	sftp     *sftp.Client
	uidMap   map[uint32]string
	gidMap   map[uint32]string
	idLoaded bool
	lastUsed time.Time
}

func (p *pooledConn) touch() {
	p.mu.Lock()
	p.lastUsed = time.Now()
	p.mu.Unlock()
}

func (p *pooledConn) closeAll() {
	p.mu.Lock()
	sftpCli := p.sftp
	p.sftp = nil
	p.mu.Unlock()
	if sftpCli != nil {
		_ = sftpCli.Close()
	}
	if p.client != nil {
		_ = p.client.Close()
	}
	for i := len(p.jumpClients) - 1; i >= 0; i-- {
		if p.jumpClients[i] != nil {
			_ = p.jumpClients[i].Close()
		}
	}
}

func (p *pooledConn) getSFTP() (*sftp.Client, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.lastUsed = time.Now()
	if p.sftp != nil {
		return p.sftp, nil
	}
	cli, err := sftp.NewClient(p.client)
	if err != nil {
		return nil, err
	}
	p.sftp = cli
	return cli, nil
}

// Manager coordinates persisted SSH folders/hosts, pooled multiplexed SSH/SFTP
// connections, interactive shell sessions, and remote monitoring.
type Manager struct {
	store       Store
	onSecret    func(string)
	dialTimeout time.Duration
	idleTimeout time.Duration

	mu     sync.RWMutex
	conns  map[string]*pooledConn
	shells map[string]*ShellSession
}

// NewManager creates a Manager backed by opts.Store.
func NewManager(opts Options) *Manager {
	dialTimeout := opts.DialTimeout
	if dialTimeout <= 0 {
		dialTimeout = defaultDialTimeout
	}
	idleTimeout := opts.IdleTimeout
	if idleTimeout <= 0 {
		idleTimeout = defaultIdleTimeout
	}
	m := &Manager{
		store:       opts.Store,
		onSecret:    opts.OnSecret,
		dialTimeout: dialTimeout,
		idleTimeout: idleTimeout,
		conns:       make(map[string]*pooledConn),
		shells:      make(map[string]*ShellSession),
	}
	if m.store != nil && m.onSecret != nil {
		if hosts, err := m.store.ListHosts(context.Background()); err == nil {
			for _, h := range hosts {
				m.registerHostSecrets(h)
			}
		}
	}
	return m
}

func (m *Manager) registerHostSecrets(h Host) {
	if m == nil || m.onSecret == nil {
		return
	}
	if len(h.Password) >= 6 {
		m.onSecret(h.Password)
	}
	if len(h.Passphrase) >= 6 {
		m.onSecret(h.Passphrase)
	}
	if len(h.ProxyPass) >= 6 {
		m.onSecret(h.ProxyPass)
	}
	if len(h.PrivateKey) >= 32 {
		m.onSecret(h.PrivateKey)
	}
}

// Serve maintains SSH keepalives and cleans up idle pooled connections until
// ctx is canceled, then closes all shells and connections gracefully.
func (m *Manager) Serve(ctx context.Context) error {
	if m == nil {
		<-ctx.Done()
		return ctx.Err()
	}
	keepaliveTicker := time.NewTicker(keepaliveInterval)
	reaperTicker := time.NewTicker(reaperCheckInterval)
	defer keepaliveTicker.Stop()
	defer reaperTicker.Stop()

	for {
		select {
		case <-ctx.Done():
			m.Close()
			return ctx.Err()
		case <-keepaliveTicker.C:
			m.sendKeepalives()
		case <-reaperTicker.C:
			m.reapIdleConns()
		}
	}
}

// Close closes every active shell session and pooled SSH connection.
func (m *Manager) Close() {
	if m == nil {
		return
	}
	m.mu.Lock()
	shells := make([]*ShellSession, 0, len(m.shells))
	for _, s := range m.shells {
		shells = append(shells, s)
	}
	m.shells = make(map[string]*ShellSession)

	conns := make([]*pooledConn, 0, len(m.conns))
	for _, c := range m.conns {
		conns = append(conns, c)
	}
	m.conns = make(map[string]*pooledConn)
	m.mu.Unlock()

	for _, s := range shells {
		_ = s.Close()
	}
	for _, c := range conns {
		c.closeAll()
	}
}

func (m *Manager) sendKeepalives() {
	m.mu.RLock()
	snapshot := make([]*pooledConn, 0, len(m.conns))
	for _, c := range m.conns {
		snapshot = append(snapshot, c)
	}
	m.mu.RUnlock()

	for _, c := range snapshot {
		if c.client == nil {
			continue
		}
		_, _, err := c.client.SendRequest("keepalive@openssh.com", true, nil)
		if err != nil {
			m.dropConn(c.hostID, c)
		}
	}
}

func (m *Manager) reapIdleConns() {
	now := time.Now()
	m.mu.RLock()
	activeShellHosts := make(map[string]bool)
	for _, s := range m.shells {
		if s.Snapshot().Status == ShellRunning {
			activeShellHosts[s.hostID] = true
		}
	}
	var toDrop []*pooledConn
	for hostID, c := range m.conns {
		if activeShellHosts[hostID] {
			continue
		}
		c.mu.Lock()
		idle := now.Sub(c.lastUsed) > m.idleTimeout
		c.mu.Unlock()
		if idle {
			toDrop = append(toDrop, c)
		}
	}
	m.mu.RUnlock()

	for _, c := range toDrop {
		m.dropConn(c.hostID, c)
	}
}

func (m *Manager) dropConn(hostID string, target *pooledConn) {
	m.mu.Lock()
	cur, ok := m.conns[hostID]
	if ok && (target == nil || cur == target) {
		delete(m.conns, hostID)
	} else {
		cur = nil
	}
	m.mu.Unlock()
	if cur != nil {
		cur.closeAll()
	}
}

func (m *Manager) isConnected(hostID string) bool {
	m.mu.RLock()
	_, ok := m.conns[hostID]
	m.mu.RUnlock()
	return ok
}

// --- Folder CRUD ---

func (m *Manager) ListFolders(ctx context.Context) ([]Folder, error) {
	if m == nil || m.store == nil {
		return nil, ErrStoreNotReady
	}
	return m.store.ListFolders(ctx)
}

func (m *Manager) CreateFolder(ctx context.Context, name, parentID string, sortOrder int) (Folder, error) {
	if m == nil || m.store == nil {
		return Folder{}, ErrStoreNotReady
	}
	name = strings.TrimSpace(name)
	if name == "" {
		return Folder{}, fmt.Errorf("%w: folder name is required", ErrInvalidInput)
	}
	parentID = strings.TrimSpace(parentID)
	if parentID != "" {
		if _, err := m.store.GetFolder(ctx, parentID); err != nil {
			return Folder{}, fmt.Errorf("parent folder: %w", err)
		}
	}
	now := time.Now().UnixMilli()
	f := Folder{
		ID:        newID("sshf_"),
		Name:      name,
		ParentID:  parentID,
		SortOrder: sortOrder,
		CreatedAt: now,
		UpdatedAt: now,
	}
	if err := m.store.SaveFolder(ctx, f); err != nil {
		return Folder{}, err
	}
	return f, nil
}

func (m *Manager) UpdateFolder(ctx context.Context, id, name, parentID string, sortOrder int) (Folder, error) {
	if m == nil || m.store == nil {
		return Folder{}, ErrStoreNotReady
	}
	f, err := m.store.GetFolder(ctx, id)
	if err != nil {
		return Folder{}, err
	}
	if trimmed := strings.TrimSpace(name); trimmed != "" {
		f.Name = trimmed
	}
	parentID = strings.TrimSpace(parentID)
	if parentID == id {
		return Folder{}, fmt.Errorf("%w: folder cannot be its own parent", ErrInvalidInput)
	}
	if parentID != "" {
		// Prevent folder hierarchy cycles.
		folders, listErr := m.store.ListFolders(ctx)
		if listErr != nil {
			return Folder{}, listErr
		}
		parentByID := make(map[string]string, len(folders))
		for _, item := range folders {
			parentByID[item.ID] = item.ParentID
		}
		if _, exists := parentByID[parentID]; !exists {
			return Folder{}, fmt.Errorf("%w: parent folder not found", ErrNotFound)
		}
		cur := parentID
		for cur != "" {
			if cur == id {
				return Folder{}, fmt.Errorf("%w: folder hierarchy cycle", ErrInvalidInput)
			}
			cur = parentByID[cur]
		}
	}
	f.ParentID = parentID
	f.SortOrder = sortOrder
	f.UpdatedAt = time.Now().UnixMilli()
	if err := m.store.SaveFolder(ctx, f); err != nil {
		return Folder{}, err
	}
	return f, nil
}

func (m *Manager) DeleteFolder(ctx context.Context, id string) error {
	if m == nil || m.store == nil {
		return ErrStoreNotReady
	}
	if _, err := m.store.GetFolder(ctx, id); err != nil {
		return err
	}
	return m.store.DeleteFolder(ctx, id)
}

// --- Host CRUD ---

func (m *Manager) ListHosts(ctx context.Context) ([]HostView, error) {
	if m == nil || m.store == nil {
		return nil, ErrStoreNotReady
	}
	hosts, err := m.store.ListHosts(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]HostView, 0, len(hosts))
	for _, h := range hosts {
		out = append(out, h.View(m.isConnected(h.ID)))
	}
	return out, nil
}

func (m *Manager) GetHost(ctx context.Context, id string) (HostView, error) {
	h, err := m.getHostRaw(ctx, id)
	if err != nil {
		return HostView{}, err
	}
	return h.View(m.isConnected(h.ID)), nil
}

// ResolveHost finds a host by exact ID, exact name (case-insensitive), or
// user@host / host match so AI tools can accept human-friendly names.
func (m *Manager) ResolveHost(ctx context.Context, query string) (Host, error) {
	if m == nil || m.store == nil {
		return Host{}, ErrStoreNotReady
	}
	q := strings.TrimSpace(query)
	if q == "" {
		return Host{}, fmt.Errorf("%w: host identifier is required", ErrInvalidInput)
	}
	if h, err := m.store.GetHost(ctx, q); err == nil {
		return h, nil
	}
	hosts, err := m.store.ListHosts(ctx)
	if err != nil {
		return Host{}, err
	}
	qLower := strings.ToLower(q)
	for _, h := range hosts {
		if strings.ToLower(strings.TrimSpace(h.Name)) == qLower {
			return h, nil
		}
	}
	for _, h := range hosts {
		if strings.ToLower(fmt.Sprintf("%s@%s", h.Username, h.Host)) == qLower || strings.ToLower(h.Host) == qLower {
			return h, nil
		}
	}
	return Host{}, fmt.Errorf("%w: no ssh host matching %q", ErrNotFound, q)
}

func (m *Manager) getHostRaw(ctx context.Context, id string) (Host, error) {
	if m == nil || m.store == nil {
		return Host{}, ErrStoreNotReady
	}
	id = strings.TrimSpace(id)
	if id == "" {
		return Host{}, fmt.Errorf("%w: host id is required", ErrInvalidInput)
	}
	return m.store.GetHost(ctx, id)
}

func (m *Manager) CreateHost(ctx context.Context, in HostInput) (HostView, error) {
	if m == nil || m.store == nil {
		return HostView{}, ErrStoreNotReady
	}
	h, err := normalizeHostInput(Host{}, in, true)
	if err != nil {
		return HostView{}, err
	}
	now := time.Now().UnixMilli()
	h.ID = newID("sshh_")
	h.CreatedAt = now
	h.UpdatedAt = now
	if err := m.store.SaveHost(ctx, h); err != nil {
		return HostView{}, err
	}
	m.registerHostSecrets(h)
	return h.View(false), nil
}

func (m *Manager) UpdateHost(ctx context.Context, id string, in HostInput) (HostView, error) {
	if m == nil || m.store == nil {
		return HostView{}, ErrStoreNotReady
	}
	existing, err := m.store.GetHost(ctx, id)
	if err != nil {
		return HostView{}, err
	}
	updated, err := normalizeHostInput(existing, in, false)
	if err != nil {
		return HostView{}, err
	}
	updated.ID = existing.ID
	updated.CreatedAt = existing.CreatedAt
	updated.LastConnectedAt = existing.LastConnectedAt
	updated.UpdatedAt = time.Now().UnixMilli()
	if in.ResetHostKey || updated.Host != existing.Host || updated.Port != existing.Port {
		updated.HostFingerprint = ""
	}
	if updated.ProxyType == ProxyJump && updated.JumpHostID == updated.ID {
		return HostView{}, fmt.Errorf("%w: host cannot jump through itself", ErrProxyCycle)
	}
	if err := m.store.SaveHost(ctx, updated); err != nil {
		return HostView{}, err
	}
	m.registerHostSecrets(updated)
	m.dropConn(updated.ID, nil)
	return updated.View(false), nil
}

func (m *Manager) DeleteHost(ctx context.Context, id string) error {
	if m == nil || m.store == nil {
		return ErrStoreNotReady
	}
	if _, err := m.store.GetHost(ctx, id); err != nil {
		return err
	}
	// Close any shell sessions attached to this host.
	m.mu.RLock()
	var toClose []*ShellSession
	for _, s := range m.shells {
		if s.hostID == id {
			toClose = append(toClose, s)
		}
	}
	m.mu.RUnlock()
	for _, s := range toClose {
		_ = m.CloseShell(s.id)
	}
	m.dropConn(id, nil)
	return m.store.DeleteHost(ctx, id)
}

func normalizeHostInput(existing Host, in HostInput, isCreate bool) (Host, error) {
	h := existing
	h.FolderID = strings.TrimSpace(in.FolderID)
	h.Name = strings.TrimSpace(in.Name)
	h.Host = strings.TrimSpace(in.Host)
	if h.Host == "" {
		return Host{}, fmt.Errorf("%w: host address is required", ErrInvalidInput)
	}
	if h.Name == "" {
		h.Name = h.Host
	}
	if in.Port > 0 && in.Port <= 65535 {
		h.Port = in.Port
	} else if isCreate || h.Port <= 0 {
		h.Port = 22
	}
	h.Username = strings.TrimSpace(in.Username)
	if h.Username == "" {
		h.Username = "root"
	}
	h.AuthType = in.AuthType
	h.AuthType = h.EffectiveAuthType()

	if in.ClearPassword {
		h.Password = ""
	} else if in.Password != "" {
		h.Password = in.Password
	}
	if in.ClearPrivateKey {
		h.PrivateKey = ""
	} else if in.PrivateKey != "" {
		h.PrivateKey = in.PrivateKey
	}
	if in.ClearPassphrase {
		h.Passphrase = ""
	} else if in.Passphrase != "" {
		h.Passphrase = in.Passphrase
	}

	h.ProxyType = in.ProxyType
	h.ProxyType = h.EffectiveProxyType()
	h.ProxyHost = strings.TrimSpace(in.ProxyHost)
	h.ProxyPort = in.ProxyPort
	h.ProxyUser = strings.TrimSpace(in.ProxyUser)
	if in.ClearProxyPass {
		h.ProxyPass = ""
	} else if in.ProxyPass != "" {
		h.ProxyPass = in.ProxyPass
	}
	h.JumpHostID = strings.TrimSpace(in.JumpHostID)
	h.Note = strings.TrimSpace(in.Note)
	h.AIPolicy = in.AIPolicy
	h.AIPolicy = h.EffectiveAIPolicy()
	return h, nil
}

// ImportLocalConfig imports hosts from ~/.ssh/config into the specified folder,
// skipping hosts whose Name + Host + Port already exist.
func (m *Manager) ImportLocalConfig(ctx context.Context, configPath, folderID string) ([]HostView, error) {
	if m == nil || m.store == nil {
		return nil, ErrStoreNotReady
	}
	parsed, err := ParseSSHConfig(configPath)
	if err != nil {
		return nil, err
	}
	existing, err := m.store.ListHosts(ctx)
	if err != nil {
		return nil, err
	}
	seen := make(map[string]bool, len(existing))
	for _, h := range existing {
		seen[strings.ToLower(h.Name)+"|"+strings.ToLower(h.Host)] = true
	}

	created := make([]HostView, 0, len(parsed))
	for _, h := range parsed {
		key := strings.ToLower(h.Name) + "|" + strings.ToLower(h.Host)
		if seen[key] {
			continue
		}
		if len(h.PrivateKey) > maxImportConfigKeyBytes {
			h.PrivateKey = ""
			h.AuthType = AuthPassword
		}
		view, createErr := m.CreateHost(ctx, HostInput{
			FolderID:   folderID,
			Name:       h.Name,
			Host:       h.Host,
			Port:       h.Port,
			Username:   h.Username,
			AuthType:   h.AuthType,
			PrivateKey: h.PrivateKey,
			ProxyType:  ProxyNone,
			Note:       h.Note,
			AIPolicy:   AIPolicyAskWrite,
		})
		if createErr != nil {
			continue
		}
		seen[key] = true
		created = append(created, view)
	}
	return created, nil
}

// --- Connection Pool & Execution ---

func (m *Manager) acquireConn(ctx context.Context, hostID string) (*pooledConn, Host, error) {
	host, err := m.getHostRaw(ctx, hostID)
	if err != nil {
		return nil, Host{}, err
	}

	m.mu.RLock()
	existing := m.conns[hostID]
	m.mu.RUnlock()

	if existing != nil {
		// Quick health probe via opening check or keepalive; if dead, redial.
		if _, _, kaErr := existing.client.SendRequest("keepalive@openssh.com", true, nil); kaErr == nil {
			existing.touch()
			return existing, host, nil
		}
		m.dropConn(hostID, existing)
	}

	res, err := m.dialHost(ctx, host, nil)
	if err != nil {
		return nil, Host{}, err
	}
	pc := &pooledConn{
		hostID:      hostID,
		client:      res.client,
		jumpClients: res.jumpClients,
		fingerprint: res.fingerprint,
		lastUsed:    time.Now(),
	}

	m.mu.Lock()
	if prev := m.conns[hostID]; prev != nil {
		// Another goroutine won the race; close our extra connection and reuse theirs.
		m.mu.Unlock()
		pc.closeAll()
		prev.touch()
		return prev, host, nil
	}
	m.conns[hostID] = pc
	m.mu.Unlock()

	if m.store != nil {
		_ = m.store.UpdateHostLastConnected(ctx, hostID, time.Now().UnixMilli())
	}
	return pc, host, nil
}

// TestConnection tests either an existing saved host (when hostID != "") or an
// unsaved host draft (merging stored secrets when hostID is provided).
func (m *Manager) TestConnection(ctx context.Context, hostID string, draft *HostInput) TestResult {
	start := time.Now()
	var target Host
	if strings.TrimSpace(hostID) != "" {
		existing, err := m.getHostRaw(ctx, hostID)
		if err != nil {
			return TestResult{OK: false, Error: err.Error(), LatencyMS: time.Since(start).Milliseconds()}
		}
		target = existing
		if draft != nil {
			merged, normErr := normalizeHostInput(existing, *draft, false)
			if normErr != nil {
				return TestResult{OK: false, Error: normErr.Error(), LatencyMS: time.Since(start).Milliseconds()}
			}
			merged.ID = existing.ID
			merged.HostFingerprint = existing.HostFingerprint
			if draft.ResetHostKey || merged.Host != existing.Host || merged.Port != existing.Port {
				merged.HostFingerprint = ""
			}
			target = merged
		}
	} else if draft != nil {
		built, normErr := normalizeHostInput(Host{}, *draft, true)
		if normErr != nil {
			return TestResult{OK: false, Error: normErr.Error(), LatencyMS: time.Since(start).Milliseconds()}
		}
		target = built
	} else {
		return TestResult{OK: false, Error: ErrInvalidInput.Error()}
	}

	res, err := m.dialHost(ctx, target, nil)
	elapsed := time.Since(start).Milliseconds()
	if err != nil {
		return TestResult{OK: false, LatencyMS: elapsed, Error: err.Error()}
	}
	serverVer := string(res.client.ServerVersion())
	fp := res.fingerprint
	res.closeAll()
	return TestResult{
		OK:            true,
		LatencyMS:     elapsed,
		ServerVersion: serverVer,
		Fingerprint:   fp,
	}
}

// Exec runs a single non-interactive command on hostID over the pooled SSH
// connection and returns captured stdout/stderr and exit code.
func (m *Manager) Exec(ctx context.Context, hostID, command, cwd string, timeout time.Duration) (ExecResult, error) {
	command = strings.TrimSpace(command)
	if command == "" {
		return ExecResult{}, fmt.Errorf("%w: command is required", ErrInvalidInput)
	}
	if timeout <= 0 {
		timeout = defaultExecTimeout
	}
	execCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	pc, _, err := m.acquireConn(execCtx, hostID)
	if err != nil {
		return ExecResult{}, err
	}
	sess, err := pc.client.NewSession()
	if err != nil {
		// Retry once on stale connection.
		m.dropConn(hostID, pc)
		pc, _, err = m.acquireConn(execCtx, hostID)
		if err != nil {
			return ExecResult{}, err
		}
		sess, err = pc.client.NewSession()
		if err != nil {
			return ExecResult{}, err
		}
	}
	defer sess.Close()

	stdoutBuf := &cappedBuffer{limit: maxExecOutputBytes}
	stderrBuf := &cappedBuffer{limit: maxExecOutputBytes}
	sess.Stdout = stdoutBuf
	sess.Stderr = stderrBuf

	fullCmd := command
	if trimmedCWD := strings.TrimSpace(cwd); trimmedCWD != "" {
		fullCmd = "cd " + shellQuote(trimmedCWD) + " && " + command
	}

	start := time.Now()
	if err := sess.Start(fullCmd); err != nil {
		return ExecResult{}, err
	}

	waitDone := make(chan error, 1)
	go func() {
		waitDone <- sess.Wait()
	}()

	var waitErr error
	select {
	case waitErr = <-waitDone:
	case <-execCtx.Done():
		_ = sess.Signal(ssh.SIGKILL)
		_ = sess.Close()
		waitErr = execCtx.Err()
	}

	pc.touch()
	exitCode := 0
	if waitErr != nil {
		var exitErr *ssh.ExitError
		if errors.As(waitErr, &exitErr) {
			exitCode = exitErr.ExitStatus()
		} else if errors.Is(waitErr, context.DeadlineExceeded) || errors.Is(waitErr, context.Canceled) {
			return ExecResult{
				Stdout:     stdoutBuf.String(),
				Stderr:     stderrBuf.String(),
				ExitCode:   -1,
				DurationMS: time.Since(start).Milliseconds(),
				Truncated:  stdoutBuf.truncated || stderrBuf.truncated,
			}, waitErr
		} else {
			return ExecResult{}, waitErr
		}
	}

	return ExecResult{
		Stdout:     stdoutBuf.String(),
		Stderr:     stderrBuf.String(),
		ExitCode:   exitCode,
		DurationMS: time.Since(start).Milliseconds(),
		Truncated:  stdoutBuf.truncated || stderrBuf.truncated,
	}, nil
}

type cappedBuffer struct {
	buf       bytes.Buffer
	limit     int
	truncated bool
}

func (c *cappedBuffer) Write(p []byte) (int, error) {
	origLen := len(p)
	if c.buf.Len() >= c.limit {
		c.truncated = true
		return origLen, nil
	}
	remain := c.limit - c.buf.Len()
	if len(p) > remain {
		_, _ = c.buf.Write(p[:remain])
		c.truncated = true
		return origLen, nil
	}
	_, _ = c.buf.Write(p)
	return origLen, nil
}

func (c *cappedBuffer) String() string {
	return c.buf.String()
}

func shellQuote(s string) string {
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}

// copyLimited copies at most limit bytes from r into w.
func copyLimited(w io.Writer, r io.Reader, limit int64) (int64, bool, error) {
	lr := &io.LimitedReader{R: r, N: limit + 1}
	n, err := io.Copy(w, lr)
	if err != nil {
		return n, false, err
	}
	if n > limit {
		return limit, true, nil
	}
	return n, false, nil
}
