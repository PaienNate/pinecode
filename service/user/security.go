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

	if signinThrottled(signinThrottleKey(username), signinThrottleMaxFailures, now) ||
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

	recordSigninFailure(signinThrottleKey(username), now)
	if ip != "" {
		recordSigninFailure("ip:"+ip, now)
	}
}

func recordSigninFailure(key string, now time.Time) {
	entry := signinThrottleStore.items[key]
	if entry == nil || !now.Before(entry.expiresAt) {
		entry = &signinAttempt{}
		signinThrottleStore.items[key] = entry
	}

	entry.failures++
	entry.expiresAt = now.Add(signinThrottleTTL)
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
	key := signinThrottleKey(username)
	signinThrottleStore.Lock()
	defer signinThrottleStore.Unlock()
	delete(signinThrottleStore.items, key)
}

func signinThrottleKey(username string) string {
	return "account:" + strings.ToLower(strings.TrimSpace(username))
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
