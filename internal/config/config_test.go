package config

import (
	"path/filepath"
	"testing"
)

func TestSetLoadSave(t *testing.T) {
	var c Config
	for _, kv := range [][2]string{{"customer_id", "123-456-7890"}, {"api_version", "v26"}, {"credentials_file", "/x/google-ads.yaml"}} {
		if err := c.Set(kv[0], kv[1]); err != nil {
			t.Fatal(err)
		}
	}
	if c.CustomerID != "1234567890" {
		t.Errorf("customer normalized: %s", c.CustomerID)
	}
	for _, kv := range [][2]string{{"customer_id", "abc"}, {"api_version", "26"}, {"nope", "x"}} {
		if err := c.Set(kv[0], kv[1]); err == nil {
			t.Errorf("Set(%v) should fail", kv)
		}
	}
	p := filepath.Join(t.TempDir(), "sub", "config.toml")
	if err := Save(p, c); err != nil {
		t.Fatal(err)
	}
	got, err := Load(p)
	if err != nil || got != c {
		t.Fatalf("roundtrip %v %v", got, err)
	}
	if empty, err := Load(filepath.Join(t.TempDir(), "none.toml")); err != nil || empty != (Config{}) {
		t.Errorf("missing file: %v %v", empty, err)
	}
}
