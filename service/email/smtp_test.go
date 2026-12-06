package email

import (
	"bufio"
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/base64"
	"errors"
	"net"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"auth/utils"
)

type mockSMTP struct {
	implicitTLS bool
	startTLS    bool
	authMechs   string
	hang        bool

	mu       sync.Mutex
	usedTLS  bool
	authUsed string
	data     string
}

func testTLSConfigs(t *testing.T) (*tls.Config, *tls.Config) {
	t.Helper()
	// 借用 httptest.NewTLSServer 生成的临时证书（含 example.com 与 127.0.0.1），避免手写大段 x509 模板
	ts := httptest.NewTLSServer(nil)
	cert := ts.TLS.Certificates[0]
	pool := x509.NewCertPool()
	pool.AddCert(ts.Certificate())
	ts.Close()

	return &tls.Config{Certificates: []tls.Certificate{cert}, MinVersion: tls.VersionTLS12},
		&tls.Config{RootCAs: pool, ServerName: "example.com", MinVersion: tls.VersionTLS12}
}

func (m *mockSMTP) start(t *testing.T, serverTLS *tls.Config) (string, func()) {
	t.Helper()
	var (
		ln  net.Listener
		err error
	)
	if m.implicitTLS {
		ln, err = tls.Listen("tcp", "127.0.0.1:0", serverTLS)
	} else {
		ln, err = net.Listen("tcp", "127.0.0.1:0")
	}
	if err != nil {
		t.Fatalf("listen: %v", err)
	}

	stop := make(chan struct{})
	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		for {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			wg.Add(1)
			go func(c net.Conn) {
				defer wg.Done()
				defer c.Close()
				m.serve(c, serverTLS, stop)
			}(conn)
		}
	}()
	var once sync.Once
	return ln.Addr().String(), func() { once.Do(func() { close(stop); _ = ln.Close(); wg.Wait() }) }
}

func (m *mockSMTP) serve(conn net.Conn, serverTLS *tls.Config, stop <-chan struct{}) {
	if m.hang {
		<-stop
		return
	}
	inTLS := m.implicitTLS
	if inTLS {
		m.mu.Lock()
		m.usedTLS = true
		m.mu.Unlock()
	}
	rw := bufio.NewReadWriter(bufio.NewReader(conn), bufio.NewWriter(conn))
	reply := func(s string) bool {
		_, err := rw.WriteString(s + "\r\n")
		return err == nil && rw.Flush() == nil
	}
	if !reply("220 mock ESMTP") {
		return
	}
	for {
		line, err := rw.ReadString('\n')
		if err != nil {
			return
		}
		line = strings.TrimRight(line, "\r\n")
		upper := strings.ToUpper(line)
		switch {
		case strings.HasPrefix(upper, "EHLO "):
			var caps []string
			if m.startTLS && !inTLS {
				caps = append(caps, "STARTTLS")
			}
			if m.authMechs != "" {
				caps = append(caps, "AUTH "+m.authMechs)
			}
			if len(caps) == 0 {
				reply("250 mock")
				continue
			}
			reply("250-mock")
			for i, c := range caps {
				sep := "-"
				if i == len(caps)-1 {
					sep = " "
				}
				reply("250" + sep + c)
			}
		case upper == "STARTTLS":
			if !m.startTLS || !reply("220 Ready") {
				return
			}
			tc := tls.Server(conn, serverTLS)
			if err := tc.Handshake(); err != nil {
				return
			}
			conn, inTLS = tc, true
			m.mu.Lock()
			m.usedTLS = true
			m.mu.Unlock()
			rw = bufio.NewReadWriter(bufio.NewReader(conn), bufio.NewWriter(conn))
		case strings.HasPrefix(upper, "AUTH PLAIN "):
			raw, _ := base64.StdEncoding.DecodeString(strings.TrimSpace(line[len("AUTH PLAIN "):]))
			if string(raw) != "\x00u\x00p" {
				reply("535 Auth failed")
				continue
			}
			m.mu.Lock()
			m.authUsed = "PLAIN"
			m.mu.Unlock()
			reply("235 OK")
		case upper == "AUTH LOGIN":
			reply("334 " + base64.StdEncoding.EncodeToString([]byte("Username:")))
			uLine, _ := rw.ReadString('\n')
			reply("334 " + base64.StdEncoding.EncodeToString([]byte("Password:")))
			pLine, _ := rw.ReadString('\n')
			u, _ := base64.StdEncoding.DecodeString(strings.TrimSpace(uLine))
			p, _ := base64.StdEncoding.DecodeString(strings.TrimSpace(pLine))
			if string(u) != "u" || string(p) != "p" {
				reply("535 Auth failed")
				continue
			}
			m.mu.Lock()
			m.authUsed = "LOGIN"
			m.mu.Unlock()
			reply("235 OK")
		case strings.HasPrefix(upper, "MAIL FROM:"), strings.HasPrefix(upper, "RCPT TO:"):
			reply("250 OK")
		case upper == "DATA":
			reply("354 Go ahead")
			var b strings.Builder
			for {
				l, err := rw.ReadString('\n')
				if err != nil || l == ".\r\n" || l == ".\n" {
					break
				}
				b.WriteString(l)
			}
			m.mu.Lock()
			m.data = b.String()
			m.mu.Unlock()
			reply("250 OK")
		case upper == "QUIT":
			reply("221 Bye")
			return
		default:
			reply("500 Unknown")
		}
	}
}

func newTestClient(addr string, port int, tlsMode string, clientTLS *tls.Config) *SMTPClient {
	return &SMTPClient{
		host: "example.com", port: port, tlsMode: tlsMode, timeout: 3 * time.Second,
		username: "u", password: "p", from: "noreply@example.com", fromName: "海豹认证",
		tlsConfig: clientTLS,
		dialContext: func(ctx context.Context, network, _ string) (net.Conn, error) {
			return (&net.Dialer{}).DialContext(ctx, network, addr)
		},
	}
}

func TestSMTPStartTLSOnPort80(t *testing.T) {
	serverTLS, clientTLS := testTLSConfigs(t)
	srv := &mockSMTP{startTLS: true, authMechs: "PLAIN LOGIN"}
	addr, stop := srv.start(t, serverTLS)
	defer stop()

	if err := newTestClient(addr, 80, smtpTLSModeStartTLS, clientTLS).SendVerifyCode("a@example.com", "654321", 10); err != nil {
		t.Fatalf("send failed: %v", err)
	}
	stop()
	if !srv.usedTLS || srv.authUsed != "PLAIN" || !strings.Contains(srv.data, "654321") || !strings.Contains(srv.data, "Subject: =?utf-8?b?") {
		t.Fatalf("unexpected delivery state: tls=%v auth=%q", srv.usedTLS, srv.authUsed)
	}
}

func TestSMTPRejectsMissingStartTLSAndInvalidMode(t *testing.T) {
	_, clientTLS := testTLSConfigs(t)
	srv := &mockSMTP{startTLS: false, authMechs: "PLAIN"}
	addr, stop := srv.start(t, nil)
	defer stop()

	for _, mode := range []string{smtpTLSModeAuto, smtpTLSModeStartTLS} {
		err := newTestClient(addr, 80, mode, clientTLS).Send("a@example.com", "Hi", "Body")
		if err == nil || !strings.Contains(err.Error(), "does not support STARTTLS") {
			t.Fatalf("mode=%q: expected STARTTLS error, got %v", mode, err)
		}
	}
	if err := newTestClient(addr, 80, "bad-mode", clientTLS).Send("a@example.com", "Hi", "Body"); err == nil {
		t.Fatal("expected invalid mode error")
	}
}

func TestSMTPImplicitTLSAndLoginFallback(t *testing.T) {
	serverTLS, clientTLS := testTLSConfigs(t)
	srv := &mockSMTP{implicitTLS: true, authMechs: "LOGIN"}
	addr, stop := srv.start(t, serverTLS)
	defer stop()

	if err := newTestClient(addr, 465, smtpTLSModeAuto, clientTLS).Send("a@example.com", "Hi", "Body"); err != nil {
		t.Fatalf("implicit TLS failed: %v", err)
	}
	stop()
	if !srv.usedTLS || srv.authUsed != "LOGIN" {
		t.Fatalf("expected implicit TLS + LOGIN, got tls=%v auth=%q", srv.usedTLS, srv.authUsed)
	}
}

func TestSMTPTimeoutDoesNotHang(t *testing.T) {
	srv := &mockSMTP{hang: true}
	addr, stop := srv.start(t, nil)
	defer stop()

	for _, tc := range []struct {
		port int
		mode string
	}{{465, smtpTLSModeTLS}, {80, smtpTLSModeStartTLS}} {
		c := newTestClient(addr, tc.port, tc.mode, nil)
		c.timeout = 200 * time.Millisecond
		start := time.Now()
		err := c.Send("a@example.com", "Timeout", "Body")
		var netErr net.Error
		if err == nil || (!errors.Is(err, context.DeadlineExceeded) && (!errors.As(err, &netErr) || !netErr.Timeout())) {
			t.Fatalf("mode=%s: expected timeout error, got %v", tc.mode, err)
		}
		if elapsed := time.Since(start); elapsed < 150*time.Millisecond || elapsed > 2*time.Second {
			t.Fatalf("mode=%s: unexpected elapsed %v", tc.mode, elapsed)
		}
	}
}

func TestSMTPBackupFailoverAndLegacyConfig(t *testing.T) {
	serverTLS, clientTLS := testTLSConfigs(t)

	// 1) 旧配置兼容：不填 smtpTlsMode / smtpTimeout / smtpBackups，仅填 host + 80 端口即可走 STARTTLS
	legacySrv := &mockSMTP{startTLS: true, authMechs: "PLAIN"}
	legacyAddr, stopLegacy := legacySrv.start(t, serverTLS)
	defer stopLegacy()

	InitSMTPClient(&utils.EmailConfig{
		Enabled:      true,
		SMTPHost:     "example.com",
		SMTPPort:     80,
		SMTPUsername: "u",
		SMTPPassword: "p",
		FromAddress:  "noreply@example.com",
	})
	defer InitSMTPClient(nil)

	legacyClient := GetSMTPClient()
	legacyClient.tlsConfig = clientTLS
	legacyClient.dialContext = func(ctx context.Context, network, _ string) (net.Conn, error) {
		return (&net.Dialer{}).DialContext(ctx, network, legacyAddr)
	}
	if err := legacyClient.Send("a@example.com", "Legacy", "OK"); err != nil {
		t.Fatalf("legacy config send failed: %v", err)
	}
	stopLegacy()
	if !legacySrv.usedTLS || legacySrv.authUsed != "PLAIN" {
		t.Fatalf("legacy config should negotiate STARTTLS+PLAIN, got tls=%v auth=%q", legacySrv.usedTLS, legacySrv.authUsed)
	}

	// 2) 多级备用渠道顺延：primary(80) 超时 -> backup-1(465 同域继承凭据但失败) -> backup-2(成功)
	hangSrv := &mockSMTP{hang: true}
	hangAddr, stopHang := hangSrv.start(t, nil)
	defer stopHang()

	brokenSrv := &mockSMTP{startTLS: false}
	brokenAddr, stopBroken := brokenSrv.start(t, nil)
	defer stopBroken()

	okSrv := &mockSMTP{startTLS: true, authMechs: "PLAIN"}
	okAddr, stopOk := okSrv.start(t, serverTLS)
	defer stopOk()

	InitSMTPClient(&utils.EmailConfig{
		Enabled:      true,
		SMTPHost:     "example.com",
		SMTPPort:     80,
		SMTPTimeout:  1,
		SMTPUsername: "u",
		SMTPPassword: "p",
		FromAddress:  "noreply@example.com",
		SMTPBackups: []utils.SMTPChannelConfig{
			{Name: "same-host-465", SMTPPort: 465}, // 同域省略 host/账号密码，应继承主凭据且 tlsMode=auto
			{Name: "other-host", SMTPHost: "backup.local", SMTPPort: 587, FromAddress: "b@example.com"},
			{Name: "final-ok", SMTPHost: "example.com", SMTPPort: 587},
		},
	})
	c := GetSMTPClient()
	// 校验跨主机备用渠道不会继承主渠道账号密码，同主机渠道会继承
	if c.channels[1].username != "u" || c.channels[1].password != "p" || c.channels[1].host != "example.com" {
		t.Fatalf("same-host backup should inherit host/credentials: %+v", c.channels[1])
	}
	if c.channels[2].username != "" || c.channels[2].password != "" {
		t.Fatalf("different-host backup must not inherit primary credentials: %+v", c.channels[2])
	}

	c.channels[0].timeout = 150 * time.Millisecond
	c.tlsConfig = clientTLS
	var tried []string
	c.dialContext = func(ctx context.Context, network, addr string) (net.Conn, error) {
		tried = append(tried, addr)
		target := okAddr
		switch addr {
		case "example.com:80":
			target = hangAddr
		case "example.com:465", "backup.local:587":
			target = brokenAddr
		}
		return (&net.Dialer{}).DialContext(ctx, network, target)
	}

	if err := c.Send("a@example.com", "Failover", "Hello"); err != nil {
		t.Fatalf("expected failover to final-ok, got err: %v", err)
	}
	stopOk()
	if got := strings.Join(tried, " -> "); got != "example.com:80 -> example.com:465 -> backup.local:587 -> example.com:587" {
		t.Fatalf("unexpected failover sequence: %s", got)
	}
	if !okSrv.usedTLS || okSrv.authUsed != "PLAIN" {
		t.Fatalf("expected final-ok TLS+PLAIN, got tls=%v auth=%q", okSrv.usedTLS, okSrv.authUsed)
	}

	// 3) 全部渠道失败时返回聚合错误
	c.channels = c.channels[:2]
	err := c.Send("a@example.com", "AllFail", "Body")
	if err == nil || !strings.Contains(err.Error(), "所有 SMTP 渠道均发送失败") || !strings.Contains(err.Error(), "same-host-465") {
		t.Fatalf("expected aggregated failover error, got: %v", err)
	}
}
