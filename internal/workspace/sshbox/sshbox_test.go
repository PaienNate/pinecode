package sshbox

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/binary"
	"encoding/pem"
	"errors"
	"io"
	"io/fs"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/pkg/sftp"
	"golang.org/x/crypto/ssh"
)

// memoryStore is a minimal in-memory Store for pure-Go sshbox unit tests.
type memoryStore struct {
	mu      sync.Mutex
	folders map[string]Folder
	hosts   map[string]Host
}

func newMemoryStore() *memoryStore {
	return &memoryStore{
		folders: make(map[string]Folder),
		hosts:   make(map[string]Host),
	}
}

func (s *memoryStore) ListFolders(context.Context) ([]Folder, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]Folder, 0, len(s.folders))
	for _, f := range s.folders {
		out = append(out, f)
	}
	return out, nil
}

func (s *memoryStore) GetFolder(_ context.Context, id string) (Folder, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	f, ok := s.folders[id]
	if !ok {
		return Folder{}, ErrNotFound
	}
	return f, nil
}

func (s *memoryStore) SaveFolder(_ context.Context, f Folder) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.folders[f.ID] = f
	return nil
}

func (s *memoryStore) DeleteFolder(_ context.Context, id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.folders, id)
	return nil
}

func (s *memoryStore) ListHosts(context.Context) ([]Host, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]Host, 0, len(s.hosts))
	for _, h := range s.hosts {
		out = append(out, h)
	}
	return out, nil
}

func (s *memoryStore) GetHost(_ context.Context, id string) (Host, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	h, ok := s.hosts[id]
	if !ok {
		return Host{}, ErrNotFound
	}
	return h, nil
}

func (s *memoryStore) SaveHost(_ context.Context, h Host) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.hosts[h.ID] = h
	return nil
}

func (s *memoryStore) DeleteHost(_ context.Context, id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.hosts, id)
	return nil
}

func (s *memoryStore) UpdateHostFingerprint(_ context.Context, id, fp string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	h, ok := s.hosts[id]
	if !ok {
		return ErrNotFound
	}
	h.HostFingerprint = fp
	s.hosts[id] = h
	return nil
}

func (s *memoryStore) UpdateHostLastConnected(_ context.Context, id string, ts int64) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	h, ok := s.hosts[id]
	if !ok {
		return ErrNotFound
	}
	h.LastConnectedAt = ts
	s.hosts[id] = h
	return nil
}

type testSSHServer struct {
	addr        string
	port        int
	fingerprint string
	clientKey   string
	sftpRoot    string
	closeFn     func()
}

func startTestSSHServer(t *testing.T, password string) *testSSHServer {
	t.Helper()

	// Host key
	_, hostPriv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	hostSigner, err := ssh.NewSignerFromKey(hostPriv)
	if err != nil {
		t.Fatal(err)
	}

	// Client key
	clientPub, clientPriv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	clientSSHPub, err := ssh.NewPublicKey(clientPub)
	if err != nil {
		t.Fatal(err)
	}
	pemBlock, err := ssh.MarshalPrivateKey(clientPriv, "")
	if err != nil {
		t.Fatal(err)
	}
	clientKeyPEM := string(pem.EncodeToMemory(pemBlock))

	sftpRoot := t.TempDir()
	if err := os.WriteFile(filepath.Join(sftpRoot, "hello.txt"), []byte("pinecode-sftp-ok"), 0o644); err != nil {
		t.Fatal(err)
	}

	cfg := &ssh.ServerConfig{
		PasswordCallback: func(_ ssh.ConnMetadata, pass []byte) (*ssh.Permissions, error) {
			if string(pass) == password {
				return &ssh.Permissions{}, nil
			}
			return nil, errors.New("bad password")
		},
		PublicKeyCallback: func(_ ssh.ConnMetadata, key ssh.PublicKey) (*ssh.Permissions, error) {
			if bytes.Equal(key.Marshal(), clientSSHPub.Marshal()) {
				return &ssh.Permissions{}, nil
			}
			return nil, errors.New("unknown public key")
		},
	}
	cfg.AddHostKey(hostSigner)

	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}

	done := make(chan struct{})
	go func() {
		defer close(done)
		for {
			conn, acceptErr := ln.Accept()
			if acceptErr != nil {
				return
			}
			go handleTestSSHConn(conn, cfg, sftpRoot)
		}
	}()

	_, portStr, _ := net.SplitHostPort(ln.Addr().String())
	portNum, _ := strconv.Atoi(portStr)
	return &testSSHServer{
		addr:        "127.0.0.1",
		port:        portNum,
		fingerprint: ssh.FingerprintSHA256(hostSigner.PublicKey()),
		clientKey:   clientKeyPEM,
		sftpRoot:    sftpRoot,
		closeFn: func() {
			_ = ln.Close()
			<-done
		},
	}
}

func handleTestSSHConn(raw net.Conn, cfg *ssh.ServerConfig, sftpRoot string) {
	defer raw.Close()
	sconn, chans, reqs, err := ssh.NewServerConn(raw, cfg)
	if err != nil {
		return
	}
	defer sconn.Close()

	go func() {
		for req := range reqs {
			if req.WantReply {
				_ = req.Reply(true, nil)
			}
		}
	}()

	for newChan := range chans {
		if newChan.ChannelType() != "session" {
			_ = newChan.Reject(ssh.UnknownChannelType, "unsupported")
			continue
		}
		ch, requests, err := newChan.Accept()
		if err != nil {
			continue
		}
		go handleTestSSHSession(ch, requests, sftpRoot)
	}
}

func handleTestSSHSession(ch ssh.Channel, requests <-chan *ssh.Request, sftpRoot string) {
	defer ch.Close()
	for req := range requests {
		switch req.Type {
		case "pty-req", "window-change":
			if req.WantReply {
				_ = req.Reply(true, nil)
			}
		case "exec":
			if req.WantReply {
				_ = req.Reply(true, nil)
			}
			var payload struct{ Command string }
			_ = ssh.Unmarshal(req.Payload, &payload)
			_, _ = io.WriteString(ch, "EXEC:"+payload.Command+"\n")
			sendExitStatus(ch, 0)
			return
		case "shell":
			if req.WantReply {
				_ = req.Reply(true, nil)
			}
			_, _ = io.WriteString(ch, "SHELL_READY\x1b]7;file://test-host/tmp\x07\n")
			buf := make([]byte, 128)
			n, _ := ch.Read(buf)
			if n > 0 {
				_, _ = ch.Write(buf[:n])
			}
			sendExitStatus(ch, 0)
			return
		case "subsystem":
			if len(req.Payload) >= 4 {
				n := binary.BigEndian.Uint32(req.Payload[:4])
				name := string(req.Payload[4 : 4+n])
				if name == "sftp" {
					if req.WantReply {
						_ = req.Reply(true, nil)
					}
					srv, err := sftp.NewServer(ch, sftp.WithServerWorkingDirectory(sftpRoot))
					if err == nil {
						_ = srv.Serve()
						_ = srv.Close()
					}
					return
				}
			}
			if req.WantReply {
				_ = req.Reply(false, nil)
			}
		default:
			if req.WantReply {
				_ = req.Reply(false, nil)
			}
		}
	}
}

func sendExitStatus(ch ssh.Channel, status uint32) {
	var b [4]byte
	binary.BigEndian.PutUint32(b[:], status)
	_, _ = ch.SendRequest("exit-status", false, b[:])
}

func TestManagerLifecycleExecSFTPShellAndTOFU(t *testing.T) {
	t.Parallel()

	srv := startTestSSHServer(t, "s3cr3t-pass")
	defer srv.closeFn()

	var capturedSecrets []string
	mgr := NewManager(Options{
		Store: newMemoryStore(),
		OnSecret: func(s string) {
			capturedSecrets = append(capturedSecrets, s)
		},
		DialTimeout: 5 * time.Second,
	})
	defer mgr.Close()

	ctx := context.Background()

	// Create folder + host with password auth
	folder, err := mgr.CreateFolder(ctx, "Production", "", 1)
	if err != nil {
		t.Fatalf("CreateFolder: %v", err)
	}
	host, err := mgr.CreateHost(ctx, HostInput{
		FolderID: folder.ID,
		Name:     "prod-web",
		Host:     srv.addr,
		Port:     srv.port,
		Username: "alice",
		AuthType: AuthPassword,
		Password: "s3cr3t-pass",
		Note:     "primary node",
		AIPolicy: AIPolicyAskWrite,
	})
	if err != nil {
		t.Fatalf("CreateHost: %v", err)
	}
	if !host.HasPassword || len(capturedSecrets) == 0 {
		t.Fatalf("expected password stored and secret registered, got hasPassword=%v secrets=%d", host.HasPassword, len(capturedSecrets))
	}

	// TestConnection succeeds and observes TOFU fingerprint
	tr := mgr.TestConnection(ctx, host.ID, nil)
	if !tr.OK || tr.Fingerprint != srv.fingerprint {
		t.Fatalf("TestConnection failed: %+v (want fp %s)", tr, srv.fingerprint)
	}

	// Exec works and persists TOFU fingerprint
	execRes, err := mgr.Exec(ctx, host.ID, "uname -a", "", 5*time.Second)
	if err != nil {
		t.Fatalf("Exec: %v", err)
	}
	if execRes.ExitCode != 0 || !strings.Contains(execRes.Stdout, "EXEC:uname -a") {
		t.Fatalf("unexpected exec result: %+v", execRes)
	}

	// Verify stored TOFU fingerprint is enforced: tampering stored FP must fail
	if err := mgr.store.UpdateHostFingerprint(ctx, host.ID, "SHA256:tampered"); err != nil {
		t.Fatal(err)
	}
	mgr.dropConn(host.ID, nil)
	if _, err := mgr.Exec(ctx, host.ID, "id", "", 5*time.Second); !errors.Is(err, ErrHostKeyMismatch) {
		t.Fatalf("expected ErrHostKeyMismatch, got %v", err)
	}
	// Restore valid fingerprint
	_ = mgr.store.UpdateHostFingerprint(ctx, host.ID, srv.fingerprint)

	// SFTP ListDir, ReadFile, WriteFile, Mkdir, Rename, Remove
	listing, err := mgr.ListDir(ctx, host.ID, srv.sftpRoot)
	if err != nil {
		t.Fatalf("ListDir: %v", err)
	}
	foundHello := false
	for _, e := range listing.Entries {
		if e.Name == "hello.txt" {
			foundHello = true
			if len(e.Mode) != 10 || !strings.HasPrefix(e.Mode, "-") {
				t.Fatalf("unexpected Unix mode string: %q", e.Mode)
			}
		}
	}
	if !foundHello {
		t.Fatalf("hello.txt not found in SFTP listing: %+v", listing.Entries)
	}

	readBytes, trunc, err := mgr.ReadFile(ctx, host.ID, filepath.Join(srv.sftpRoot, "hello.txt"), 1024)
	if err != nil || trunc || string(readBytes) != "pinecode-sftp-ok" {
		t.Fatalf("ReadFile unexpected: data=%q trunc=%v err=%v", string(readBytes), trunc, err)
	}

	remoteUpload := filepath.Join(srv.sftpRoot, "uploaded.txt")
	if _, err := mgr.WriteFile(ctx, host.ID, remoteUpload, strings.NewReader("new-payload")); err != nil {
		t.Fatalf("WriteFile: %v", err)
	}
	renamed := filepath.Join(srv.sftpRoot, "renamed.txt")
	if err := mgr.Rename(ctx, host.ID, remoteUpload, renamed); err != nil {
		t.Fatalf("Rename: %v", err)
	}
	if err := mgr.Remove(ctx, host.ID, renamed); err != nil {
		t.Fatalf("Remove: %v", err)
	}

	// Key-based auth host
	keyHost, err := mgr.CreateHost(ctx, HostInput{
		Name:       "key-node",
		Host:       srv.addr,
		Port:       srv.port,
		Username:   "bob",
		AuthType:   AuthKey,
		PrivateKey: srv.clientKey,
	})
	if err != nil {
		t.Fatalf("CreateHost key: %v", err)
	}
	if res := mgr.TestConnection(ctx, keyHost.ID, nil); !res.OK {
		t.Fatalf("key auth failed: %+v", res)
	}

	// Interactive shell + OSC 7 CWD tracking
	sh, err := mgr.OpenShell(ctx, host.ID, 100, 30)
	if err != nil {
		t.Fatalf("OpenShell: %v", err)
	}
	_, events, unsub := sh.Subscribe()
	defer unsub()
	_, _ = sh.Write([]byte("ping"))

	deadline := time.After(3 * time.Second)
	gotCWD := ""
	for gotCWD == "" {
		select {
		case ev := <-events:
			if ev.Kind == EventCWD {
				gotCWD = ev.CWD
			}
		case <-deadline:
			// Check snapshot in case CWD arrived before Subscribe
			gotCWD = sh.Snapshot().CWD
			if gotCWD == "" {
				t.Fatalf("expected OSC 7 CWD /tmp, got empty")
			}
		}
	}
	if gotCWD != "/tmp" {
		t.Fatalf("expected CWD /tmp, got %q", gotCWD)
	}
}

func TestParseMonitorOutputAndDeltas(t *testing.T) {
	t.Parallel()

	sample1 := `===HOST===
prod-node-1
===OS===
Linux 6.8.0-45 x86_64
===UPTIME===
86465.25 12345.00
===LOAD===
0.42 0.31 0.25 1/240 1234
===CPU===
cpu  1000 0 500 8500 0 0 0 0 0 0
===CORES===
4
===MEM===
MemTotal:        8000000 kB
MemAvailable:    6000000 kB
SwapTotal:       2000000 kB
SwapFree:        1500000 kB
===DISK===
/dev/vda1 100000000 40000000 60000000 40% /
===NET===
Inter-|   Receive | Transmit
    lo: 999999 10 0 0 0 0 0 0 999999 10 0 0 0 0 0 0
  eth0: 10000 10 0 0 0 0 0 0 20000 10 0 0 0 0 0 0
===PROC===
  101 root      12.4  3.2 262144 /usr/bin/postgres -D /var/lib/postgresql
  205 www-data   4.1  1.5  98304 nginx: worker process
  309 root       0.2  0.1   4096 ps -eo pid=,user=,pcpu=,pmem=,rss=,args=
`
	m1, raw1 := ParseMonitorOutput(sample1, 1000, nil)
	if m1.Hostname != "prod-node-1" || m1.CPUCores != 4 || m1.UptimeSec != 86465 {
		t.Fatalf("unexpected sample1 metrics: %+v", m1)
	}
	if len(m1.Processes) != 2 || m1.Processes[0].PID != 101 || m1.Processes[0].CPUPercent != 12.4 || m1.Processes[0].RSSBytes != 262144*1024 {
		t.Fatalf("unexpected parsed processes: %+v", m1.Processes)
	}
	if m1.MemTotalBytes != 8000000*1024 || m1.MemUsedBytes != 2000000*1024 {
		t.Fatalf("unexpected memory metrics: total=%d used=%d", m1.MemTotalBytes, m1.MemUsedBytes)
	}
	if m1.DiskTotalBytes != 100000000*1024 || m1.DiskUsedBytes != 40000000*1024 {
		t.Fatalf("unexpected disk metrics: total=%d used=%d", m1.DiskTotalBytes, m1.DiskUsedBytes)
	}

	// Second sample 2 seconds later: +100 busy, +100 idle => 50% CPU; +4000 Rx => 2000 B/s
	sample2 := strings.Replace(sample1, "cpu  1000 0 500 8500", "cpu  1100 0 500 8600", 1)
	sample2 = strings.Replace(sample2, "eth0: 10000 10 0 0 0 0 0 0 20000", "eth0: 14000 10 0 0 0 0 0 0 26000", 1)
	m2, _ := ParseMonitorOutput(sample2, 3000, &raw1)
	if m2.CPUPercent != 50.0 {
		t.Fatalf("expected 50.0%% CPU, got %.1f%%", m2.CPUPercent)
	}
	if m2.NetRxBytesPerSec != 2000 || m2.NetTxBytesPerSec != 3000 {
		t.Fatalf("unexpected net throughput: rx=%.0f tx=%.0f", m2.NetRxBytesPerSec, m2.NetTxBytesPerSec)
	}
}

func TestFormatUnixModeAndParseSSHConfig(t *testing.T) {
	t.Parallel()

	if got := formatUnixMode(0o664, false, false); got != "-rw-rw-r--" {
		t.Fatalf("formatUnixMode(0664) = %q, want -rw-rw-r--", got)
	}
	if got := formatUnixMode(fs.ModeDir|0o755, true, false); got != "drwxr-xr-x" {
		t.Fatalf("formatUnixMode(dir 0755) = %q, want drwxr-xr-x", got)
	}

	dir := t.TempDir()
	cfgPath := filepath.Join(dir, "config")
	content := `
Host *
  ServerAliveInterval 60

Host bastion prod-api
  HostName 10.0.0.5
  Port 2222
  User deploy
`
	if err := os.WriteFile(cfgPath, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	hosts, err := ParseSSHConfig(cfgPath)
	if err != nil {
		t.Fatalf("ParseSSHConfig: %v", err)
	}
	if len(hosts) != 2 || hosts[0].Name != "bastion" || hosts[0].Port != 2222 || hosts[0].Username != "deploy" {
		t.Fatalf("unexpected parsed hosts: %+v", hosts)
	}
}
