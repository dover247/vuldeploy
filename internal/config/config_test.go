package config

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestShortDuration(t *testing.T) {
	for d, want := range map[time.Duration]string{8 * time.Hour: "8h", 90 * time.Minute: "1h30m", 45 * time.Second: "45s", 30 * time.Minute: "30m"} {
		if got := ShortDuration(d); got != want {
			t.Errorf("ShortDuration(%v) = %q, want %q", d, got, want)
		}
	}
}

func TestValidMemory(t *testing.T) {
	for _, ok := range []string{"512m", "2g", "1G", "100000k", "6m", "6291456", "8589934591g"} {
		if !ValidMemory(ok) {
			t.Errorf("%s should be valid", ok)
		}
	}
	// 0 would remove the limit; below 6m Docker refuses; 8589934592g is
	// 2^63 bytes, past int64.
	for _, bad := range []string{"", "lots", "2gb", "-1g", "g", "0", "0g", "0.0m", "5m", "1k", "6291455b",
		"8589934592g", "9999999999999999999999g", "99999999999999999999"} {
		if ValidMemory(bad) || MemoryBytes(bad) != 0 {
			t.Errorf("%s should be invalid (bytes %d)", bad, MemoryBytes(bad))
		}
	}
	if MemoryBytes("2g") != 2<<30 || MemoryBytes("512m") != 512<<20 || MemoryBytes("6m") != MinMemory {
		t.Error("MemoryBytes")
	}
}

func TestUserLimits(t *testing.T) {
	dir := t.TempDir()
	s, err := Load(Options{Config: "/nonexistent.toml", StateDir: dir}, map[string]string{})
	if err != nil || s.UserPids != 512 || s.UserCPUs != "1.0" {
		t.Fatalf("defaults: %+v %v", s, err)
	}
	file := filepath.Join(dir, "c.toml")
	_ = os.WriteFile(file, []byte("user_pids = 0\nuser_cpus = 2.5\n"), 0o600)
	if s, err = Load(Options{Config: file, StateDir: dir}, map[string]string{}); err != nil || s.UserPids != 0 || s.UserCPUs != "2.5" {
		t.Fatalf("file: %+v %v", s, err)
	}
	for _, text := range []string{"user_pids = -1", "user_cpus = \"lots\"", "user_cpus = -1", "user_memory = \"0\"", "user_memory = \"99999999999g\""} {
		_ = os.WriteFile(file, []byte(text), 0o600)
		if _, err := Load(Options{Config: file, StateDir: dir}, map[string]string{}); err == nil {
			t.Errorf("%q: want an error", text)
		}
	}
	if v := s.Values(); v["user_pids"] != "0" || v["user_cpus"] != "2.5" {
		t.Errorf("Values = %v", v)
	}
}

func TestPrecedence(t *testing.T) {
	dir := t.TempDir()
	file := filepath.Join(dir, "config.toml")
	_ = os.WriteFile(file, []byte("network = \"fromfile\"\njobs = 7\nuser_max_labs = 5\nlab_ttl = \"2h\"\n"), 0o600)
	s, err := Load(Options{Config: file, StateDir: dir}, map[string]string{"VULDEPLOY_NETWORK": "fromenv"})
	if err != nil {
		t.Fatal(err)
	}
	if s.Network != "fromenv" || s.Jobs != 7 || s.UserMaxLabs != 5 || s.LabTTL != 2*time.Hour {
		t.Fatalf("settings = %+v", s)
	}
	s, err = Load(Options{Config: file, StateDir: dir, Network: "fromflag"}, map[string]string{"VULDEPLOY_NETWORK": "fromenv"})
	if err != nil || s.Network != "fromflag" {
		t.Fatalf("flag should win: %v %v", s.Network, err)
	}
}

func TestBadConfig(t *testing.T) {
	dir := t.TempDir()
	for _, text := range []string{"jobs = 0", "memory = \"lots\"", "nope = 1", "expiry_action = \"explode\"", "lab_ttl = \"soon\"", "[[["} {
		file := filepath.Join(dir, "c.toml")
		_ = os.WriteFile(file, []byte(text), 0o600)
		if _, err := Load(Options{Config: file, StateDir: dir}, map[string]string{}); err == nil {
			t.Errorf("%q: want an error", text)
		}
	}
}

func TestTemplateParses(t *testing.T) {
	dir := t.TempDir()
	file := filepath.Join(dir, "config.toml")
	if err := WriteTemplate(file, false); err != nil {
		t.Fatal(err)
	}
	if _, err := Load(Options{Config: file, StateDir: dir}, map[string]string{}); err != nil {
		t.Fatalf("template does not load: %v", err)
	}
	if err := WriteTemplate(file, false); err == nil {
		t.Error("overwrote without force")
	}
}

// lab_ttl takes the same durations as session_idle and audit_retention.
func TestDurationsAcceptDays(t *testing.T) {
	dir := t.TempDir()
	file := filepath.Join(dir, "c.toml")
	_ = os.WriteFile(file, []byte("lab_ttl = \"1d\"\nsession_idle = \"2d\"\naudit_retention = \"30d\"\n"), 0o600)
	s, err := Load(Options{Config: file, StateDir: dir}, map[string]string{})
	if err != nil {
		t.Fatal(err)
	}
	if s.LabTTL != 24*time.Hour || s.SessionIdle != 48*time.Hour || s.AuditRetention != 30*24*time.Hour {
		t.Fatalf("settings = %v %v %v", s.LabTTL, s.SessionIdle, s.AuditRetention)
	}
	if v := s.Values()["lab_ttl"]; v != "1d" {
		t.Errorf("Values lab_ttl = %q", v)
	}
	s, err = Load(Options{Config: file, StateDir: dir}, map[string]string{"VULDEPLOY_LAB_TTL": "90m"})
	if err != nil || s.LabTTL != 90*time.Minute {
		t.Fatalf("env: %v %v", s, err)
	}
	for _, bad := range []string{"-1h", "1w", "-2d"} {
		_ = os.WriteFile(file, []byte("lab_ttl = \""+bad+"\"\n"), 0o600)
		if _, err := Load(Options{Config: file, StateDir: dir}, map[string]string{}); err == nil {
			t.Errorf("lab_ttl %q: want an error", bad)
		}
	}
}
