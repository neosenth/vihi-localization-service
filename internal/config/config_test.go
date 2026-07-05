package config

import "testing"

func TestDatabasePoolDefaultsSizedForMergedBinary(t *testing.T) {
	// The merged server+worker binary (TARGET=all) shares one pool between the
	// API request path and all NATS consumer lanes, so the default is 50.
	t.Setenv("DB_MAX_OPEN_CONNS", "")
	cfg, err := Load()
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if got := cfg.Database.MaxOpenConns; got != 50 {
		t.Fatalf("default MaxOpenConns = %d, want 50", got)
	}
}

func TestDatabasePoolMaxOpenConnsOverride(t *testing.T) {
	t.Setenv("DB_MAX_OPEN_CONNS", "12")
	cfg, err := Load()
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if got := cfg.Database.MaxOpenConns; got != 12 {
		t.Fatalf("MaxOpenConns = %d, want 12", got)
	}
}
