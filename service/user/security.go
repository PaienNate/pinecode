package user

import (
	"strings"
	"sync"
	"time"

	"github.com/alexedwards/argon2id"
)

func NormalizeEmail(email string) string {
	return strings.ToLower(strings.TrimSpace(email))
}

const (
	signinThrottleMaxFailures   = 10
	signinThrottleMaxIPFailures = 30
	signinThrottleTTL           = 15 * time.Minute
	signinThrottleMaxEntries    = 20000
)

type signinAttempt struct {
	failures  int
	expiresAt time.Time
}

var signinThrottleStore struct {
	sync.Mutex
	items       map[string]*signinAttempt
	nextCleanup time.Time
}

func init() {
	signinThrottleStore.items = make(map[string]*signinAttempt)
	signinThrottleStore.nextCleanup = time.Now().Add(signinThrottleTTL)
}

func CheckSigninAllowed(username, ip string) error {
	now := time.Now()

	signinThrottleStore.Lock()
	defer signinThrottleStore.Unlock()
	cleanupSigninAttempts(now)

	if signinThrottled(signinThrottleAccountKey(username, ip), signinThrottleMaxFailures, now) ||
		(ip != "" && signinThrottled("ip:"+ip, signinThrottleMaxIPFailures, now)) {
		return ErrTooManyRequests
	}
	return nil
}

func signinThrottled(key string, limit int, now time.Time) bool {
	entry := signinThrottleStore.items[key]
	return entry != nil && now.Before(entry.expiresAt) && entry.failures >= limit
}

func RecordSigninFailure(username, ip string) {
	now := time.Now()

	signinThrottleStore.Lock()
	defer signinThrottleStore.Unlock()

	recordSigninFailure(signinThrottleAccountKey(username, ip), now)
	if ip != "" {
		recordSigninFailure("ip:"+ip, now)
	}
}

func recordSigninFailure(key string, now time.Time) {
	entry := signinThrottleStore.items[key]
	if entry == nil || !now.Before(entry.expiresAt) {
		evictSigninThrottleIfFull(now)
		entry = &signinAttempt{}
		signinThrottleStore.items[key] = entry
	}

	entry.failures++
	entry.expiresAt = now.Add(signinThrottleTTL)
}

func evictSigninThrottleIfFull(now time.Time) {
	if len(signinThrottleStore.items) < signinThrottleMaxEntries {
		return
	}
	for k, e := range signinThrottleStore.items {
		if !now.Before(e.expiresAt) {
			delete(signinThrottleStore.items, k)
		}
	}
	for len(signinThrottleStore.items) >= signinThrottleMaxEntries {
		var oldestKey string
		var oldestAt time.Time
		for k, e := range signinThrottleStore.items {
			if oldestKey == "" || e.expiresAt.Before(oldestAt) {
				oldestKey = k
				oldestAt = e.expiresAt
			}
		}
		if oldestKey == "" {
			break
		}
		delete(signinThrottleStore.items, oldestKey)
	}
}

func cleanupSigninAttempts(now time.Time) {
	if now.Before(signinThrottleStore.nextCleanup) {
		return
	}
	for key, entry := range signinThrottleStore.items {
		if now.After(entry.expiresAt) {
			delete(signinThrottleStore.items, key)
		}
	}
	signinThrottleStore.nextCleanup = now.Add(signinThrottleTTL)
}

func RecordSigninSuccess(username, ip string) {
	key := signinThrottleAccountKey(username, ip)
	signinThrottleStore.Lock()
	defer signinThrottleStore.Unlock()
	delete(signinThrottleStore.items, key)
}

func signinThrottleAccountKey(username, ip string) string {
	acct := strings.ToLower(strings.TrimSpace(username))
	if ip != "" {
		return "ip-account:" + ip + ":" + acct
	}
	return "account:" + acct
}

// 密码哈希参数 (OWASP 推荐)
var hashParams = &argon2id.Params{
	Memory:      64 * 1024,
	Iterations:  3,
	Parallelism: 4,
	SaltLength:  16,
	KeyLength:   32,
}

// 自定义前缀（隐藏具体算法）
const (
	storagePrefix  = "$v1$"
	internalPrefix = "$argon2id$"
)

// HashPassword 哈希密码
// 存储格式: $v1$v=19$m=65536,t=3,p=4$<salt>$<hash>
func HashPassword(password string) (string, error) {
	if password == "" {
		return "", ErrInvalidCredentials
	}

	hash, err := argon2id.CreateHash(password, hashParams)
	if err != nil {
		return "", err
	}

	return strings.Replace(hash, internalPrefix, storagePrefix, 1), nil
}

// VerifyPassword 验证密码
func VerifyPassword(password, hash string) bool {
	if password == "" || hash == "" {
		return false
	}

	internalHash := strings.Replace(hash, storagePrefix, internalPrefix, 1)

	match, err := argon2id.ComparePasswordAndHash(password, internalHash)
	if err != nil {
		return false
	}
	return match
}
