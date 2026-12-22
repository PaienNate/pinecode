package kvstore

import (
	"errors"
	"testing"
	"time"
)

func TestMemoryStoreBatchAndMetadata(t *testing.T) {
	store := NewMemoryStore()
	if err := store.SetMany(map[string][]byte{"k:b": []byte("2"), "k:a": []byte("1")}, 0); err != nil {
		t.Fatalf("SetMany: %v", err)
	}

	values, err := store.GetMany("k:a", "k:b", "k:missing")
	if err != nil || len(values) != 2 || string(values["k:a"]) != "1" || string(values["k:b"]) != "2" {
		t.Fatalf("GetMany = (%v, %v)", values, err)
	}

	exists, err := store.Exists("k:a")
	if err != nil || !exists {
		t.Fatalf("Exists(k:a) = (%v, %v), want true", exists, err)
	}

	ttl, err := store.TTL("k:a")
	if err != nil || ttl != 0 {
		t.Fatalf("TTL(k:a) = (%v, %v), want (0, nil)", ttl, err)
	}

	if err := store.Expire("k:a", time.Minute); err != nil {
		t.Fatalf("Expire: %v", err)
	}
	ttl, err = store.TTL("k:a")
	if err != nil || ttl <= 0 || ttl > time.Minute {
		t.Fatalf("TTL after Expire = (%v, %v)", ttl, err)
	}

	if err := store.Expire("k:missing", time.Minute); !errors.Is(err, ErrNotFound) {
		t.Fatalf("Expire(missing) = %v, want ErrNotFound", err)
	}
	if _, err := store.TTL("k:missing"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("TTL(missing) = %v, want ErrNotFound", err)
	}
}

func TestMemoryStoreScanPaginationAndGlob(t *testing.T) {
	store := NewMemoryStore()
	_ = store.SetMany(map[string][]byte{
		"uikv:u1:a": []byte("1"),
		"uikv:u1:b": []byte("2"),
		"uikv:u1:c": []byte("3"),
		"uikv:u2:a": []byte("4"),
		"other":     []byte("5"),
	}, 0)

	var found []string
	cursor := uint64(0)
	for {
		keys, next, err := store.Scan(cursor, "uikv:u1:*", 2)
		if err != nil {
			t.Fatalf("Scan: %v", err)
		}
		found = append(found, keys...)
		if next == 0 {
			break
		}
		cursor = next
	}
	if len(found) != 3 || found[0] != "uikv:u1:a" || found[1] != "uikv:u1:b" || found[2] != "uikv:u1:c" {
		t.Fatalf("Scan found %v, want uikv:u1:a/b/c", found)
	}

	keys, next, err := store.Scan(0, EscapeGlob("uikv:u1:")+"*", 10)
	if err != nil || next != 0 || len(keys) != 3 {
		t.Fatalf("Escaped prefix scan = (%v, %d, %v)", keys, next, err)
	}
}

func TestMatchGlob(t *testing.T) {
	cases := []struct {
		pattern string
		name    string
		want    bool
	}{
		{"a*", "abc", true},
		{"a?c", "abc", true},
		{"a[bd]c", "abc", true},
		{"a[bd]c", "acc", false},
		{"a[^b]c", "abc", false},
		{"a[^b]c", "acc", true},
		{"a[!b]c", "acc", true},
		{"a[0-9]c", "a5c", true},
		{EscapeGlob("uikv:u[1]:*") + "*", "uikv:u[1]:*:key", true},
	}
	for _, tc := range cases {
		if got := Match(tc.pattern, tc.name); got != tc.want {
			t.Errorf("Match(%q, %q) = %v, want %v", tc.pattern, tc.name, got, tc.want)
		}
	}
}
