package email

import (
	"crypto/rand"
	"crypto/subtle"
	"encoding/hex"
	"errors"
	"math/big"
	"sync"
	"time"
)

var ErrVerifyCodeDailyLimitExceeded = errors.New("verify code daily limit exceeded")

const (
	defaultVerifyCodeTTLSeconds            = 600 // 10分钟
	defaultVerifyCodeResendIntervalSeconds = 60  // 60秒
	defaultVerifyCodeDailyMax              = 7
	verifyCodeReservationTimeout           = 90 * time.Second
	maxVerifyCodeEntries                   = 10000
)

// VerifyCodeManager 验证码管理器
type VerifyCodeManager struct {
	mu            sync.Mutex
	entries       map[string]*codeEntry
	ttl           time.Duration // 验证码有效期
	resendGap     time.Duration // 重发间隔
	dailyMaxSends int           // 每日最大发送次数（每个邮箱）
	stopCh        chan struct{}
	stopOnce      sync.Once
}

type codeEntry struct {
	code           string
	expiredAt      time.Time
	verifyFailures int

	lastSentAt time.Time // 上次成功发送时间

	dailyDate  string // YYYY-MM-DD (local)
	dailyCount int

	reservedID string
	reservedAt time.Time
}

var (
	verifyCodeMu      sync.Mutex
	verifyCodeManager *VerifyCodeManager
)

// InitVerifyCodeManager 初始化验证码管理器
func InitVerifyCodeManager(ttlSeconds, resendIntervalSeconds, dailyMaxSends int) {
	if ttlSeconds <= 0 {
		ttlSeconds = defaultVerifyCodeTTLSeconds
	}
	if resendIntervalSeconds <= 0 {
		resendIntervalSeconds = defaultVerifyCodeResendIntervalSeconds
	}
	if dailyMaxSends <= 0 {
		dailyMaxSends = defaultVerifyCodeDailyMax
	}
	mgr := &VerifyCodeManager{
		entries:       make(map[string]*codeEntry),
		ttl:           time.Duration(ttlSeconds) * time.Second,
		resendGap:     time.Duration(resendIntervalSeconds) * time.Second,
		dailyMaxSends: dailyMaxSends,
		stopCh:        make(chan struct{}),
	}
	verifyCodeMu.Lock()
	prev := verifyCodeManager
	verifyCodeManager = mgr
	verifyCodeMu.Unlock()
	if prev != nil {
		prev.Stop()
	}

	// 启动清理过期验证码的 goroutine
	go mgr.cleanupLoop()
}

// Stop 停止后台清理协程
func (m *VerifyCodeManager) Stop() {
	if m == nil {
		return
	}
	m.stopOnce.Do(func() {
		if m.stopCh != nil {
			close(m.stopCh)
		}
	})
}

// GetVerifyCodeManager 获取验证码管理器
func GetVerifyCodeManager() *VerifyCodeManager {
	verifyCodeMu.Lock()
	defer verifyCodeMu.Unlock()
	return verifyCodeManager
}

// NewCode 生成6位数字验证码（不存储）
func (m *VerifyCodeManager) NewCode() string {
	return generateRandomCode(6)
}

// ReserveSend 发送验证码前进行限流检查，并创建一次发送预留（避免并发重复发送）
//
// - wait>0: 表示需要等待 wait 时间后再试（不占用次数）
// - ErrVerifyCodeDailyLimitExceeded: 表示今日发送次数已达上限
func (m *VerifyCodeManager) ReserveSend(email string) (reservedID string, wait time.Duration, err error) {
	now := time.Now()
	today := now.Format("2006-01-02")

	m.mu.Lock()
	defer m.mu.Unlock()

	entry := m.getOrCreateEntryLocked(email)

	// 清理过期验证码
	if entry.code != "" && now.After(entry.expiredAt) {
		entry.code = ""
		entry.expiredAt = time.Time{}
	}

	// 重置每日计数
	if entry.dailyDate != today {
		entry.dailyDate = today
		entry.dailyCount = 0
	}

	// 如果存在正在处理的发送预留，短时间内直接提示稍后再试
	if entry.reservedID != "" {
		elapsed := now.Sub(entry.reservedAt)
		if elapsed < verifyCodeReservationTimeout {
			return "", verifyCodeReservationTimeout - elapsed, nil
		}
		// 预留超时，清理掉
		entry.reservedID = ""
		entry.reservedAt = time.Time{}
	}

	// 今日发送次数上限
	if m.dailyMaxSends > 0 && entry.dailyCount >= m.dailyMaxSends {
		return "", 0, ErrVerifyCodeDailyLimitExceeded
	}

	// 重发间隔
	if m.resendGap > 0 && !entry.lastSentAt.IsZero() {
		nextAllowedAt := entry.lastSentAt.Add(m.resendGap)
		if now.Before(nextAllowedAt) {
			return "", nextAllowedAt.Sub(now), nil
		}
	}

	reservedID = generateReservationID()
	entry.reservedID = reservedID
	entry.reservedAt = now
	return reservedID, 0, nil
}

// CommitSend 在邮件发送成功后提交验证码与次数
func (m *VerifyCodeManager) CommitSend(email, reservedID, code string) bool {
	now := time.Now()
	today := now.Format("2006-01-02")

	m.mu.Lock()
	defer m.mu.Unlock()

	entry, ok := m.entries[email]
	if !ok {
		return false
	}
	if entry.reservedID != reservedID {
		return false
	}

	// 跨天：重置每日计数
	if entry.dailyDate != today {
		entry.dailyDate = today
		entry.dailyCount = 0
	}

	entry.code = code
	entry.expiredAt = now.Add(m.ttl)
	entry.verifyFailures = 0
	entry.lastSentAt = now
	entry.dailyCount++

	entry.reservedID = ""
	entry.reservedAt = time.Time{}

	return true
}

// CancelSend 在邮件发送失败时取消预留，不影响下一次重试
func (m *VerifyCodeManager) CancelSend(email, reservedID string) {
	m.mu.Lock()
	defer m.mu.Unlock()

	entry, ok := m.entries[email]
	if !ok {
		return
	}
	if entry.reservedID != reservedID {
		return
	}
	entry.reservedID = ""
	entry.reservedAt = time.Time{}
}

// VerifyCode 验证验证码，验证成功后删除
func (m *VerifyCodeManager) VerifyCode(email, code string) bool {
	now := time.Now()

	m.mu.Lock()
	defer m.mu.Unlock()

	entry, ok := m.entries[email]
	if !ok || entry.code == "" {
		return false
	}

	// 检查是否过期
	if now.After(entry.expiredAt) {
		entry.code = ""
		entry.expiredAt = time.Time{}
		return false
	}

	// 验证码匹配
	if subtle.ConstantTimeCompare([]byte(entry.code), []byte(code)) == 1 {
		entry.code = "" // 验证成功后删除
		entry.expiredAt = time.Time{}
		return true
	}

	entry.verifyFailures++
	if entry.verifyFailures >= 5 {
		entry.code = ""
		entry.expiredAt = time.Time{}
	}
	return false
}

// GetTTLMinutes 获取验证码有效期（分钟）
func (m *VerifyCodeManager) GetTTLMinutes() int {
	return int(m.ttl.Minutes())
}

// GetResendIntervalSeconds 获取验证码重发间隔（秒）
func (m *VerifyCodeManager) GetResendIntervalSeconds() int {
	return int(m.resendGap.Seconds())
}

// GetDailyMaxSends 获取验证码每日最大发送次数（每个邮箱）
func (m *VerifyCodeManager) GetDailyMaxSends() int {
	return m.dailyMaxSends
}

// cleanupLoop 定期清理过期的验证码
func (m *VerifyCodeManager) cleanupLoop() {
	ticker := time.NewTicker(time.Minute)
	defer ticker.Stop()
	for {
		select {
		case <-m.stopCh:
			return
		case <-ticker.C:
			m.cleanup()
		}
	}
}

func (m *VerifyCodeManager) cleanup() {
	now := time.Now()

	m.mu.Lock()
	defer m.mu.Unlock()

	for email, entry := range m.entries {
		if entry.code != "" && now.After(entry.expiredAt) {
			entry.code = ""
			entry.expiredAt = time.Time{}
		}
		if entry.reservedID != "" && now.Sub(entry.reservedAt) > verifyCodeReservationTimeout {
			entry.reservedID = ""
			entry.reservedAt = time.Time{}
		}

		// 没有验证码、没有预留：清理长期不活跃记录避免无限增长
		if entry.code == "" && entry.reservedID == "" {
			if entry.lastSentAt.IsZero() || now.Sub(entry.lastSentAt) > 48*time.Hour {
				delete(m.entries, email)
			}
		}
	}
}

func (m *VerifyCodeManager) getOrCreateEntryLocked(email string) *codeEntry {
	entry, ok := m.entries[email]
	if ok {
		return entry
	}
	if len(m.entries) >= maxVerifyCodeEntries {
		now := time.Now()
		for k, e := range m.entries {
			if (e.code == "" || now.After(e.expiredAt)) && (e.reservedID == "" || now.Sub(e.reservedAt) > verifyCodeReservationTimeout) {
				if e.lastSentAt.IsZero() || now.Sub(e.lastSentAt) > 48*time.Hour {
					delete(m.entries, k)
				}
			}
		}
		for len(m.entries) >= maxVerifyCodeEntries {
			var oldestKey string
			var oldestAt time.Time
			for k, e := range m.entries {
				ts := e.lastSentAt
				if ts.IsZero() {
					ts = e.reservedAt
				}
				if oldestKey == "" || ts.Before(oldestAt) {
					oldestKey = k
					oldestAt = ts
				}
			}
			if oldestKey == "" {
				break
			}
			delete(m.entries, oldestKey)
		}
	}
	entry = &codeEntry{}
	m.entries[email] = entry
	return entry
}

// generateRandomCode 生成指定长度的随机数字验证码
func generateRandomCode(length int) string {
	const digits = "0123456789"
	code := make([]byte, length)
	for i := range length {
		n, _ := rand.Int(rand.Reader, big.NewInt(int64(len(digits))))
		code[i] = digits[n.Int64()]
	}
	return string(code)
}

func generateReservationID() string {
	bytes := make([]byte, 16)
	if _, err := rand.Read(bytes); err != nil {
		return generateRandomCode(16)
	}
	return hex.EncodeToString(bytes)
}
