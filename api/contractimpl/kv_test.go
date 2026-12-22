package contractimpl

import (
	"context"
	"path/filepath"
	"strings"
	"testing"

	"auth/api/contract"
	"auth/model"
	"auth/utils"
)

func TestKVSetListDelete(t *testing.T) {
	dbFile := filepath.Join(t.TempDir(), "kv.db")
	if err := model.DBInit(&utils.AppConfig{DSN: dbFile, DBLogLevel: 1, AutoMigrate: true}); err != nil {
		t.Fatalf("DBInit: %v", err)
	}
	defer model.DBClose()

	d := Deps{}
	ctx := context.Background()

	set := &contract.KVSetRequest{Body: contract.KVSetRequestBody{Items: []contract.KVSetItem{
		{Key: "settings.v3", Value: `{"theme":"dark"}`},
		{Key: "opencode.global.dat:layout", Value: `{"sessionTabs":{}}`},
		{Key: "other:key", Value: `"x"`},
	}}}
	res, err := d.kvSet(ctx, set)
	if err != nil || res.Body.Data.Written != 3 {
		t.Fatalf("kvSet = (%+v, %v), want 3 written", res, err)
	}

	list, err := d.kvList(ctx, &contract.KVListRequest{})
	if err != nil {
		t.Fatalf("kvList: %v", err)
	}
	if list.Body.Scope != "local" || len(list.Body.Data) != 3 {
		t.Fatalf("kvList scope=%q len=%d, want local/3", list.Body.Scope, len(list.Body.Data))
	}
	values := map[string]string{}
	for _, item := range list.Body.Data {
		values[item.Key] = item.Value
	}
	if values["settings.v3"] != `{"theme":"dark"}` || values["opencode.global.dat:layout"] != `{"sessionTabs":{}}` {
		t.Fatalf("kvList values = %v", values)
	}

	filtered, err := d.kvList(ctx, &contract.KVListRequest{Prefix: "opencode.global.dat:"})
	if err != nil || len(filtered.Body.Data) != 1 || filtered.Body.Data[0].Key != "opencode.global.dat:layout" {
		t.Fatalf("filtered kvList = (%+v, %v)", filtered, err)
	}

	if _, err := d.kvDelete(ctx, &contract.KVDeleteRequest{Body: contract.KVDeleteRequestBody{Keys: []string{"settings.v3"}}}); err != nil {
		t.Fatalf("kvDelete: %v", err)
	}
	list, err = d.kvList(ctx, &contract.KVListRequest{})
	if err != nil || len(list.Body.Data) != 2 {
		t.Fatalf("after delete kvList = (%+v, %v)", list, err)
	}
}

func TestKVListPagination(t *testing.T) {
	dbFile := filepath.Join(t.TempDir(), "kv.db")
	if err := model.DBInit(&utils.AppConfig{DSN: dbFile, DBLogLevel: 1, AutoMigrate: true}); err != nil {
		t.Fatalf("DBInit: %v", err)
	}
	defer model.DBClose()

	d := Deps{}
	ctx := context.Background()
	items := make([]contract.KVSetItem, 0, 7)
	for i := range 7 {
		items = append(items, contract.KVSetItem{Key: "k" + string(rune('a'+i)), Value: strings.Repeat("x", i+1)})
	}
	if _, err := d.kvSet(ctx, &contract.KVSetRequest{Body: contract.KVSetRequestBody{Items: items}}); err != nil {
		t.Fatalf("kvSet: %v", err)
	}

	seen := map[string]string{}
	cursor := ""
	pages := 0
	for {
		page, err := d.kvList(ctx, &contract.KVListRequest{Limit: "2", Cursor: cursor})
		if err != nil {
			t.Fatalf("kvList page %d: %v", pages, err)
		}
		pages++
		for _, item := range page.Body.Data {
			seen[item.Key] = item.Value
		}
		if page.Body.Cursor.Next == nil {
			break
		}
		cursor = *page.Body.Cursor.Next
		if pages > 10 {
			t.Fatalf("pagination did not terminate")
		}
	}
	if len(seen) != 7 {
		t.Fatalf("pagination saw %d items, want 7", len(seen))
	}
	if pages < 2 {
		t.Fatalf("expected multiple pages, got %d", pages)
	}
}

func TestKVValidation(t *testing.T) {
	dbFile := filepath.Join(t.TempDir(), "kv.db")
	if err := model.DBInit(&utils.AppConfig{DSN: dbFile, DBLogLevel: 1, AutoMigrate: true}); err != nil {
		t.Fatalf("DBInit: %v", err)
	}
	defer model.DBClose()

	d := Deps{}
	ctx := context.Background()
	if _, err := d.kvSet(ctx, &contract.KVSetRequest{Body: contract.KVSetRequestBody{Items: []contract.KVSetItem{{Key: "", Value: "x"}}}}); err == nil {
		t.Fatal("empty key accepted")
	}
	if _, err := d.kvSet(ctx, &contract.KVSetRequest{Body: contract.KVSetRequestBody{Items: []contract.KVSetItem{{Key: "k", Value: strings.Repeat("x", kvMaxValueSize+1)}}}}); err == nil {
		t.Fatal("oversized value accepted")
	}
	if _, err := d.kvList(ctx, &contract.KVListRequest{Cursor: "not-a-cursor"}); err == nil {
		t.Fatal("invalid cursor accepted")
	}
}
