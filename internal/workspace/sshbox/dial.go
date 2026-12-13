package sshbox

import (
	"bufio"
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"golang.org/x/crypto/ssh"
	"golang.org/x/net/proxy"
)

const maxJumpDepth = 6

type dialResult struct {
	client      *ssh.Client
	jumpClients []*ssh.Client
	fingerprint string
}

func (r *dialResult) closeAll() {
	if r == nil {
		return
	}
	if r.client != nil {
		_ = r.client.Close()
	}
	for i := len(r.jumpClients) - 1; i >= 0; i-- {
		if r.jumpClients[i] != nil {
			_ = r.jumpClients[i].Close()
		}
	}
}

func (m *Manager) dialHost(ctx context.Context, host Host, visited map[string]bool) (*dialResult, error) {
	if visited == nil {
		visited = make(map[string]bool)
	}
	if host.ID != "" {
		if visited[host.ID] {
			return nil, fmt.Errorf("%w: host %s", ErrProxyCycle, host.Name)
		}
		visited[host.ID] = true
	}
	if len(visited) > maxJumpDepth {
		return nil, fmt.Errorf("%w: exceeded max jump depth (%d)", ErrProxyCycle, maxJumpDepth)
	}

	targetAddr := net.JoinHostPort(strings.TrimSpace(host.Host), strconv.Itoa(host.EffectivePort()))
	var (
		rawConn     net.Conn
		jumpClients []*ssh.Client
		err         error
	)

	switch host.EffectiveProxyType() {
	case ProxyNone:
		rawConn, err = dialDirect(ctx, targetAddr, m.dialTimeout)
	case ProxySOCKS5:
		rawConn, err = dialSOCKS5(ctx, host, targetAddr, m.dialTimeout)
	case ProxyHTTP:
		rawConn, err = dialHTTPConnect(ctx, host, targetAddr, m.dialTimeout)
	case ProxyJump:
		jumpID := strings.TrimSpace(host.JumpHostID)
		if jumpID == "" {
			return nil, fmt.Errorf("%w: jump host is required when proxyType is jump", ErrInvalidInput)
		}
		jumpHost, lookupErr := m.getHostRaw(ctx, jumpID)
		if lookupErr != nil {
			return nil, fmt.Errorf("resolve jump host %s: %w", jumpID, lookupErr)
		}
		jumpRes, jumpErr := m.dialHost(ctx, jumpHost, visited)
		if jumpErr != nil {
			return nil, fmt.Errorf("dial jump host %s: %w", jumpHost.Name, jumpErr)
		}
		jumpClients = make([]*ssh.Client, 0, len(jumpRes.jumpClients)+1)
		jumpClients = append(jumpClients, jumpRes.jumpClients...)
		jumpClients = append(jumpClients, jumpRes.client)
		rawConn, err = dialViaJump(ctx, jumpRes.client, targetAddr, m.dialTimeout)
		if err != nil {
			for i := len(jumpClients) - 1; i >= 0; i-- {
				_ = jumpClients[i].Close()
			}
		}
	}
	if err != nil {
		return nil, err
	}

	var observedFP string
	cfg, err := buildSSHClientConfig(host, m.dialTimeout, func(fp string) error {
		observedFP = fp
		if host.ID != "" && host.HostFingerprint == "" && m.store != nil {
			_ = m.store.UpdateHostFingerprint(ctx, host.ID, fp)
		}
		return nil
	})
	if err != nil {
		_ = rawConn.Close()
		for i := len(jumpClients) - 1; i >= 0; i-- {
			_ = jumpClients[i].Close()
		}
		return nil, err
	}

	// Enforce context cancellation during the SSH handshake via connection deadline.
	if deadline, ok := ctx.Deadline(); ok {
		_ = rawConn.SetDeadline(deadline)
	} else {
		_ = rawConn.SetDeadline(time.Now().Add(m.dialTimeout))
	}
	c, chans, reqs, err := ssh.NewClientConn(rawConn, targetAddr, cfg)
	if err != nil {
		_ = rawConn.Close()
		for i := len(jumpClients) - 1; i >= 0; i-- {
			_ = jumpClients[i].Close()
		}
		return nil, err
	}
	// Clear handshake deadline once established.
	_ = rawConn.SetDeadline(time.Time{})

	client := ssh.NewClient(c, chans, reqs)
	return &dialResult{
		client:      client,
		jumpClients: jumpClients,
		fingerprint: observedFP,
	}, nil
}

func buildSSHClientConfig(host Host, timeout time.Duration, onObservedFP func(string) error) (*ssh.ClientConfig, error) {
	user := strings.TrimSpace(host.Username)
	if user == "" {
		user = "root"
	}

	var authMethods []ssh.AuthMethod
	if host.EffectiveAuthType() == AuthKey && strings.TrimSpace(host.PrivateKey) != "" {
		var (
			signer ssh.Signer
			err    error
		)
		keyBytes := []byte(host.PrivateKey)
		if host.Passphrase != "" {
			signer, err = ssh.ParsePrivateKeyWithPassphrase(keyBytes, []byte(host.Passphrase))
		} else {
			signer, err = ssh.ParsePrivateKey(keyBytes)
		}
		if err != nil {
			return nil, fmt.Errorf("%w: parse private key: %w", ErrInvalidInput, err)
		}
		authMethods = append(authMethods, ssh.PublicKeys(signer))
	}
	if host.Password != "" {
		pwd := host.Password
		authMethods = append(authMethods,
			ssh.Password(pwd),
			ssh.KeyboardInteractive(func(_, _ string, questions []string, _ []bool) ([]string, error) {
				answers := make([]string, len(questions))
				for i := range questions {
					answers[i] = pwd
				}
				return answers, nil
			}),
		)
	}
	if len(authMethods) == 0 {
		return nil, fmt.Errorf("%w: no ssh authentication credentials configured", ErrInvalidInput)
	}

	expectedFP := strings.TrimSpace(host.HostFingerprint)
	hostKeyCallback := func(_ string, _ net.Addr, key ssh.PublicKey) error {
		fp := ssh.FingerprintSHA256(key)
		if expectedFP != "" && expectedFP != fp {
			return fmt.Errorf("%w: stored %s != remote %s", ErrHostKeyMismatch, expectedFP, fp)
		}
		if onObservedFP != nil {
			return onObservedFP(fp)
		}
		return nil
	}

	return &ssh.ClientConfig{
		User:            user,
		Auth:            authMethods,
		HostKeyCallback: hostKeyCallback,
		Timeout:         timeout,
		ClientVersion:   "SSH-2.0-PineCodeSSH",
	}, nil
}

func dialDirect(ctx context.Context, addr string, timeout time.Duration) (net.Conn, error) {
	d := &net.Dialer{Timeout: timeout, KeepAlive: 30 * time.Second}
	return d.DialContext(ctx, "tcp", addr)
}

func dialSOCKS5(ctx context.Context, host Host, targetAddr string, timeout time.Duration) (net.Conn, error) {
	proxyHost := strings.TrimSpace(host.ProxyHost)
	if proxyHost == "" || host.ProxyPort <= 0 {
		return nil, fmt.Errorf("%w: socks5 proxy host and port are required", ErrInvalidInput)
	}
	var auth *proxy.Auth
	if host.ProxyUser != "" || host.ProxyPass != "" {
		auth = &proxy.Auth{User: host.ProxyUser, Password: host.ProxyPass}
	}
	base := &net.Dialer{Timeout: timeout, KeepAlive: 30 * time.Second}
	d, err := proxy.SOCKS5("tcp", net.JoinHostPort(proxyHost, strconv.Itoa(host.ProxyPort)), auth, base)
	if err != nil {
		return nil, fmt.Errorf("create socks5 dialer: %w", err)
	}
	if cd, ok := d.(proxy.ContextDialer); ok {
		return cd.DialContext(ctx, "tcp", targetAddr)
	}
	return d.Dial("tcp", targetAddr)
}

type bufferedConn struct {
	net.Conn
	r *bufio.Reader
}

func (c *bufferedConn) Read(p []byte) (int, error) {
	return c.r.Read(p)
}

func dialHTTPConnect(ctx context.Context, host Host, targetAddr string, timeout time.Duration) (net.Conn, error) {
	proxyHost := strings.TrimSpace(host.ProxyHost)
	if proxyHost == "" || host.ProxyPort <= 0 {
		return nil, fmt.Errorf("%w: http proxy host and port are required", ErrInvalidInput)
	}
	proxyAddr := net.JoinHostPort(proxyHost, strconv.Itoa(host.ProxyPort))
	conn, err := dialDirect(ctx, proxyAddr, timeout)
	if err != nil {
		return nil, fmt.Errorf("dial http proxy %s: %w", proxyAddr, err)
	}

	if deadline, ok := ctx.Deadline(); ok {
		_ = conn.SetDeadline(deadline)
	} else {
		_ = conn.SetDeadline(time.Now().Add(timeout))
	}

	var req strings.Builder
	req.WriteString("CONNECT ")
	req.WriteString(targetAddr)
	req.WriteString(" HTTP/1.1\r\nHost: ")
	req.WriteString(targetAddr)
	req.WriteString("\r\n")
	if host.ProxyUser != "" || host.ProxyPass != "" {
		token := base64.StdEncoding.EncodeToString([]byte(host.ProxyUser + ":" + host.ProxyPass))
		req.WriteString("Proxy-Authorization: Basic ")
		req.WriteString(token)
		req.WriteString("\r\n")
	}
	req.WriteString("\r\n")

	if _, err := conn.Write([]byte(req.String())); err != nil {
		_ = conn.Close()
		return nil, fmt.Errorf("write http CONNECT: %w", err)
	}
	br := bufio.NewReader(conn)
	resp, err := http.ReadResponse(br, &http.Request{Method: http.MethodConnect})
	if err != nil {
		_ = conn.Close()
		return nil, fmt.Errorf("read http CONNECT response: %w", err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		_ = conn.Close()
		return nil, fmt.Errorf("http proxy rejected CONNECT (%s)", resp.Status)
	}
	_ = conn.SetDeadline(time.Time{})
	if br.Buffered() > 0 {
		return &bufferedConn{Conn: conn, r: br}, nil
	}
	return conn, nil
}

func dialViaJump(ctx context.Context, jump *ssh.Client, targetAddr string, timeout time.Duration) (net.Conn, error) {
	type res struct {
		conn net.Conn
		err  error
	}
	ch := make(chan res, 1)
	go func() {
		conn, err := jump.Dial("tcp", targetAddr)
		ch <- res{conn: conn, err: err}
	}()
	timer := time.NewTimer(timeout)
	defer timer.Stop()
	select {
	case r := <-ch:
		return r.conn, r.err
	case <-ctx.Done():
		return nil, ctx.Err()
	case <-timer.C:
		return nil, errors.New("jump host dial timed out")
	}
}

// ParseSSHConfig parses an OpenSSH client config file (e.g. ~/.ssh/config) into
// draft Host entries, skipping wildcard patterns. Identity files referenced by
// IdentityFile are read when accessible.
func ParseSSHConfig(configPath string) ([]Host, error) {
	if strings.TrimSpace(configPath) == "" {
		home, err := os.UserHomeDir()
		if err != nil {
			return nil, err
		}
		configPath = filepath.Join(home, ".ssh", "config")
	}
	raw, err := os.ReadFile(configPath)
	if err != nil {
		return nil, err
	}
	home, _ := os.UserHomeDir()

	type entry struct {
		alias        string
		hostName     string
		port         int
		user         string
		identityFile string
		proxyJump    string
	}

	var entries []*entry
	var current []*entry

	lines := strings.Split(string(raw), "\n")
	for _, rawLine := range lines {
		line := strings.TrimSpace(rawLine)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		// Strip trailing comments if separated by whitespace.
		if idx := strings.Index(line, " #"); idx >= 0 {
			line = strings.TrimSpace(line[:idx])
		}
		key, val, ok := splitSSHConfigDirective(line)
		if !ok {
			continue
		}
		switch strings.ToLower(key) {
		case "host":
			current = nil
			for _, pat := range strings.Fields(val) {
				if strings.ContainsAny(pat, "*?!") {
					continue
				}
				e := &entry{alias: pat, port: 22}
				entries = append(entries, e)
				current = append(current, e)
			}
		case "hostname":
			for _, e := range current {
				if e.hostName == "" {
					e.hostName = val
				}
			}
		case "port":
			if p, err := strconv.Atoi(val); err == nil && p > 0 && p <= 65535 {
				for _, e := range current {
					if e.port == 22 {
						e.port = p
					}
				}
			}
		case "user":
			for _, e := range current {
				if e.user == "" {
					e.user = val
				}
			}
		case "identityfile":
			for _, e := range current {
				if e.identityFile == "" {
					e.identityFile = strings.Trim(val, `"'`)
				}
			}
		case "proxyjump":
			for _, e := range current {
				if e.proxyJump == "" {
					e.proxyJump = val
				}
			}
		}
	}

	out := make([]Host, 0, len(entries))
	for _, e := range entries {
		hostAddr := e.hostName
		if hostAddr == "" {
			hostAddr = e.alias
		}
		h := Host{
			Name:      e.alias,
			Host:      hostAddr,
			Port:      e.port,
			Username:  e.user,
			AuthType:  AuthPassword,
			ProxyType: ProxyNone,
			AIPolicy:  AIPolicyAskWrite,
		}
		if e.proxyJump != "" {
			h.Note = "ProxyJump: " + e.proxyJump
		}
		if e.identityFile != "" {
			keyPath := expandHome(e.identityFile, home)
			if keyData, readErr := os.ReadFile(keyPath); readErr == nil && len(keyData) > 0 {
				h.AuthType = AuthKey
				h.PrivateKey = string(keyData)
			}
		}
		out = append(out, h)
	}
	return out, nil
}

func splitSSHConfigDirective(line string) (string, string, bool) {
	if idx := strings.IndexAny(line, " \t="); idx > 0 {
		key := strings.TrimSpace(line[:idx])
		val := strings.TrimSpace(strings.TrimLeft(line[idx:], " \t="))
		if key != "" && val != "" {
			return key, val, true
		}
	}
	return "", "", false
}

func expandHome(p, home string) string {
	if home != "" && (p == "~" || strings.HasPrefix(p, "~/") || strings.HasPrefix(p, `~\`)) {
		return filepath.Join(home, p[1:])
	}
	return p
}
