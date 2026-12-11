package model

import (
	"path/filepath"
	"testing"
	"time"

	"auth/utils"
)

func TestDBInitRejectsExternalDSNs(t *testing.T) {
	for _, dsn := range []string{
		"postgres://user:pass@localhost:5432/auth",
		"postgresql://user:pass@localhost:5432/auth",
		"mysql://user:pass@tcp(localhost:3306)/auth",
		"user:pass@tcp(localhost:3306)/auth",
	} {
		err := DBInit(&utils.AppConfig{DSN: dsn, DBLogLevel: 1})
		if err == nil {
			t.Fatalf("DBInit(%q) unexpectedly succeeded", dsn)
		}
	}
}

func TestRedkaKVPersistsAcrossRestartAndRespectsTTL(t *testing.T) {
	dir := t.TempDir()
	dbFile := filepath.Join(dir, "kv.db")
	cfg := &utils.AppConfig{
		DSN:         dbFile,
		DBLogLevel:  1,
		AutoMigrate: true,
	}

	if err := DBInit(cfg); err != nil {
		t.Fatalf("DBInit #1: %v", err)
	}
	kv := GetKV()
	if kv == nil {
		t.Fatal("GetKV() returned nil after DBInit")
	}

	// Set + Get.
	if err := kv.Set("k:hello", []byte("world"), time.Minute); err != nil {
		t.Fatalf("Set: %v", err)
	}
	got, ok, err := kv.Get("k:hello")
	if err != nil || !ok || string(got) != "world" {
		t.Fatalf("Get = (%q, %v, %v), want (world, true, nil)", string(got), ok, err)
	}

	// SetNX semantics.
	created, err := kv.SetNX("k:once", []byte("1"), time.Minute)
	if err != nil || !created {
		t.Fatalf("first SetNX = (%v, %v), want (true, nil)", created, err)
	}
	created, err = kv.SetNX("k:once", []byte("2"), time.Minute)
	if err != nil || created {
		t.Fatalf("second SetNX = (%v, %v), want (false, nil)", created, err)
	}

	// Incr + GetInt.
	n1, err := kv.Incr("k:count", 1, time.Minute)
	if err != nil || n1 != 1 {
		t.Fatalf("Incr #1 = (%d, %v), want (1, nil)", n1, err)
	}
	n2, err := kv.Incr("k:count", 2, time.Minute)
	if err != nil || n2 != 3 {
		t.Fatalf("Incr #2 = (%d, %v), want (3, nil)", n2, err)
	}

	// Short TTL expiration.
	if err := kv.Set("k:short", []byte("bye"), 30*time.Millisecond); err != nil {
		t.Fatalf("Set short: %v", err)
	}
	time.Sleep(60 * time.Millisecond)
	if _, ok, err := kv.Get("k:short"); err != nil || ok {
		t.Fatalf("expired key still visible: ok=%v err=%v", ok, err)
	}

	// Close & reopen to verify durability across restarts.
	DBClose()
	if err := DBInit(cfg); err != nil {
		t.Fatalf("DBInit #2: %v", err)
	}
	defer DBClose()

	kv2 := GetKV()
	got, ok, err = kv2.Get("k:hello")
	if err != nil || !ok || string(got) != "world" {
		t.Fatalf("after reopen Get(k:hello) = (%q, %v, %v)", string(got), ok, err)
	}
	count, ok, err := kv2.GetInt("k:count")
	if err != nil || !ok || count != 3 {
		t.Fatalf("after reopen GetInt(k:count) = (%d, %v, %v)", count, ok, err)
	}
	created, err = kv2.SetNX("k:once", []byte("3"), time.Minute)
	if err != nil || created {
		t.Fatalf("after reopen SetNX(k:once) = (%v, %v), want (false, nil)", created, err)
	}

	if err := kv2.Del("k:count"); err != nil {
		t.Fatalf("Del: %v", err)
	}
	if _, ok, err := kv2.GetInt("k:count"); err != nil || ok {
		t.Fatalf("after Del GetInt(k:count) = ok=%v err=%v", ok, err)
	}
}
