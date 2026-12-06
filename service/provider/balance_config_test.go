package provider

import (
	"context"
	"testing"

	"auth/model"
)

func TestBalanceConfigRoundTrip(t *testing.T) {
	db := testDB(t)
	token := "console-secret"
	row, err := Create(context.Background(), db, Input{Name: "relay", Type: "openai", BaseURL: unreachableBase, APIKey: "inference-secret", Balance: &BalanceConfig{Adapter: "newapi", Endpoint: "https://console.example/sub/", Unit: "CNY", QuotaPerUnit: 500000}, BalanceToken: &token})
	if err != nil {
		t.Fatal(err)
	}
	cfg, err := Balance(*row)
	if err != nil || cfg.Endpoint != "https://console.example/sub" || row.BalanceToken != token {
		t.Fatalf("round trip: %#v %v", cfg, err)
	}
	row, err = Update(db, row.ID, Input{DisplayName: "Renamed"})
	if err != nil || row.BalanceToken != token {
		t.Fatal("omitted token must be retained", err)
	}
	empty := ""
	row, err = Update(db, row.ID, Input{BalanceToken: &empty})
	if err != nil || row.BalanceToken != "" {
		t.Fatal("explicit token clear failed", err)
	}
	row, err = Update(db, row.ID, Input{BalanceToken: &token})
	if err != nil {
		t.Fatal(err)
	}
	_, err = Update(db, row.ID, Input{Balance: &BalanceConfig{Adapter: "newapi", Endpoint: "https://other.example", Unit: "quota"}})
	if err == nil {
		t.Fatal("endpoint change must require resubmission of token")
	}
	row, err = Update(db, row.ID, Input{Balance: &BalanceConfig{Adapter: "glm-coding"}})
	if err != nil || row.BalanceToken != "" {
		t.Fatal("adapter switch retained old token", err)
	}
	row, err = Update(db, row.ID, Input{BalanceToken: &token})
	if err != nil {
		t.Fatal(err)
	}
	row, err = Update(db, row.ID, Input{Balance: &BalanceConfig{Adapter: "off"}})
	if err != nil || row.BalanceToken != "" || row.BalanceConfig != "" {
		t.Fatal("disable did not clear config", err)
	}
	if row.APIKey != "inference-secret" {
		t.Fatal("balance changed inference credential")
	}
}

func TestBalanceMigrationPreservesProvider(t *testing.T) {
	db := testDB(t)
	if err := db.Exec("DROP TABLE provider").Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Exec("CREATE TABLE provider (id TEXT PRIMARY KEY, name TEXT NOT NULL, type TEXT NOT NULL, api_key TEXT, models TEXT)").Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Exec(`INSERT INTO provider(id,name,type,api_key,models) VALUES('old','old','openai','keep-key','[]')`).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.AutoMigrate(&model.ProviderModel{}); err != nil {
		t.Fatal(err)
	}
	row, err := Get(db, "old")
	if err != nil {
		t.Fatal(err)
	}
	cfg, err := Balance(*row)
	if err != nil || cfg.Adapter != "off" || row.APIKey != "keep-key" || row.Models != "[]" {
		t.Fatalf("migration changed old provider: %#v %v", row, err)
	}
}

func TestBalanceConfigValidation(t *testing.T) {
	for _, cfg := range []BalanceConfig{
		{Adapter: "invented"}, {Adapter: "newapi", Endpoint: "http://public.example", Unit: "CNY", QuotaPerUnit: 500000},
		{Adapter: "newapi", Endpoint: "https://user:secret@public.example", Unit: "CNY", QuotaPerUnit: 500000},
		{Adapter: "newapi", Endpoint: "https://public.example", Unit: "CNY", QuotaPerUnit: 0},
	} {
		if _, err := normalizeBalance(cfg); err == nil {
			t.Errorf("accepted invalid config: %#v", cfg)
		}
	}
}
