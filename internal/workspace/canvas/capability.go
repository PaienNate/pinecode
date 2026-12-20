package canvas

import (
	"crypto/rand"
	"sync"
	"time"
)

const CapabilityTTL = 5 * time.Minute
const maxLeases = 2048

// Claim binds one view of a frame to its workspace and resource version.
type Claim struct{ Session, File, Frame, Workspace, Root, Stamp, Page string }

type lease struct {
	claim Claim
	until time.Time
}

// Leases hold opaque addresses in memory. Resource requests never extend a
// lease: only the parent viewer's frame requests can renew it.
type Leases struct {
	mu      sync.Mutex
	entries map[string]lease
}

func NewLeases() *Leases { return &Leases{entries: make(map[string]lease)} }

func (l *Leases) Open(token string, claim Claim, now time.Time) string {
	l.mu.Lock()
	defer l.mu.Unlock()
	until := now.Add(CapabilityTTL)
	if current, ok := l.entries[token]; ok && now.Before(current.until) && current.claim == claim {
		l.entries[token] = lease{claim, until}
		return token
	}
	oldest := ""
	for key, entry := range l.entries {
		if !now.Before(entry.until) {
			delete(l.entries, key)
			continue
		}
		if oldest == "" || entry.until.Before(l.entries[oldest].until) {
			oldest = key
		}
	}
	if len(l.entries) >= maxLeases {
		delete(l.entries, oldest)
	}
	token = rand.Text()
	l.entries[token] = lease{claim, until}
	return token
}

func (l *Leases) Get(token string, now time.Time) (Claim, bool) {
	l.mu.Lock()
	defer l.mu.Unlock()
	entry, ok := l.entries[token]
	return entry.claim, ok && now.Before(entry.until)
}

// Report serializes close and report publication for this lease so a late
// diagnostic cannot resurrect a closed view. publish runs while the lease lock
// is held and must not call back into this type: a nested Report/Get would wait
// for the lock it already holds.
func (l *Leases) Report(token string, now time.Time, closed bool, publish func()) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	if entry, ok := l.entries[token]; !ok || !now.Before(entry.until) {
		return false
	}
	if closed {
		delete(l.entries, token)
	}
	publish()
	return true
}
