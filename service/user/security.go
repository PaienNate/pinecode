package user

import (
	"strings"
	"sync"
	"time"

	"github.com/alexedwards/argon2id"

	"auth/internal/host/kvstore"
)

func NormalizeEmail(email string) string {
	return strings.ToLower(strings.TrimSpace(email))
}

const (
	signinThrottleMaxFailures   = 10
	signinThrottleMaxIPFailures = 30
	signinThrottleTTL           = 15 * time.Minute
	signinThrottleMaxEntries    = 20000
	signinThrottleKeyPrefix     = "auth:throttle:"
)

type signinAttempt struct {
	failures  int
	expiresAt time.Time
}

var signinThrottleStore struct {
	sync.Mutex
	items       map[string]*signinAttempt
	nextCleanup time.Time
	kv          kvstore.Store
}

// SetSigninThrottleStore injects a persistent KV/TTL store (e.g. Redka) so
// login brute-force counters survive process restarts. Pass nil for memory-only.
func SetSigninThrottleStore(store kvstore.Store) {
	signinThrottleStore.Lock()
	signinThrottleStore.kv = store
	signinThrottleStore.Unlock()
}

func ensureSigninThrottleItemsLocked(now time.Time) {
	if signinThrottleStore.items == nil {
		signinThrottleStore.items = make(map[string]*signinAttempt)
		signinThrottleStore.nextCleanup = now.Add(signinThrottleTTL)
	}
}

func getSigninThrottleKV() kvstore.Store {
	signinThrottleStore.Lock()
	store := signinThrottleStore.kv
	signinThrottleStore.Unlock()
	return store
}

func CheckSigninAllowed(username, ip string) error {
	accountKey := signinThrottleAccountKey(username, ip)
	if store := getSigninThrottleKV(); store != nil {
		if count, ok, err := store.GetInt(signinThrottleKeyPrefix + accountKey); err == nil {
			if ok && count >= signinThrottleMaxFailures {
				return ErrTooManyRequests
			}
			if ip == "" {
				return nil
			}
			if ipCount, ipOK, ipErr := store.GetInt(signinThrottleKeyPrefix + "ip:" + ip); ipErr == nil {
				if ipOK && ipCount >= signinThrottleMaxIPFailures {
					return ErrTooManyRequests
				}
				return nil
			}
		}
	}

	now := time.Now()

	signinThrottleStore.Lock()
	defer signinThrottleStore.Unlock()
	ensureSigninThrottleItemsLocked(now)
	cleanupSigninAttempts(now)

	if signinThrottled(accountKey, signinThrottleMaxFailures, now) ||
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
	accountKey := signinThrottleAccountKey(username, ip)
	if store := getSigninThrottleKV(); store != nil {
		_, errAcct := store.Incr(signinThrottleKeyPrefix+accountKey, 1, signinThrottleTTL)
		var errIP error
		if ip != "" {
			_, errIP = store.Incr(signinThrottleKeyPrefix+"ip:"+ip, 1, signinThrottleTTL)
		}
		if errAcct == nil && errIP == nil {
			return
		}
	}

	now := time.Now()

	signinThrottleStore.Lock()
	defer signinThrottleStore.Unlock()
	ensureSigninThrottleItemsLocked(now)

	recordSigninFailure(accountKey, now)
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
	if store := getSigninThrottleKV(); store != nil {
		_ = store.Del(signinThrottleKeyPrefix + key)
	}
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
