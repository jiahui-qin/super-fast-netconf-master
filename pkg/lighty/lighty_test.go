package lighty

import "testing"

func TestNormalizeConfigDefaults(t *testing.T) {
	cfg, err := normalizeConfig(Config{})
	if err != nil {
		t.Fatalf("normalizeConfig(zero) = %v", err)
	}
	if cfg.NetconfAddr != DefaultNetconfAddr || cfg.RestconfAddr != DefaultRestconfAddr {
		t.Fatalf("default addrs = %q / %q", cfg.NetconfAddr, cfg.RestconfAddr)
	}
	if cfg.Username != DefaultUsername || cfg.Password != DefaultPassword {
		t.Fatalf("default creds = %q / %q", cfg.Username, cfg.Password)
	}
}

func TestNormalizeConfigAuthRules(t *testing.T) {
	if _, err := normalizeConfig(Config{Username: "admin"}); err == nil {
		t.Fatal("username without password accepted")
	}
	if _, err := normalizeConfig(Config{Password: "admin"}); err == nil {
		t.Fatal("password without username accepted")
	}
	// DisableAuth ignores credentials and does not inject defaults.
	cfg, err := normalizeConfig(Config{DisableAuth: true})
	if err != nil {
		t.Fatalf("DisableAuth normalize = %v", err)
	}
	if cfg.Username != "" || cfg.Password != "" || !cfg.DisableAuth {
		t.Fatalf("DisableAuth cfg = %+v", cfg)
	}
	// Ephemeral listen addresses are preserved.
	cfg, err = normalizeConfig(Config{NetconfAddr: "127.0.0.1:0", RestconfAddr: "127.0.0.1:0"})
	if err != nil || cfg.NetconfAddr != "127.0.0.1:0" || cfg.RestconfAddr != "127.0.0.1:0" {
		t.Fatalf("ephemeral addrs = %+v, %v", cfg, err)
	}
}
