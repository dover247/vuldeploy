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
	for _, ok := range []string{"512m", "2g", "1G", "100000k"} {
		if !ValidMemory(ok) {
			t.Errorf("%s should be valid", ok)
		}
	}
	for _, bad := range []string{"", "lots", "2gb", "-1g", "g"} {
		if ValidMemory(bad) {
			t.Errorf("%s should be invalid", bad)
		}
	}
	if MemoryBytes("2g") != 2<<30 || MemoryBytes("512m") != 512<<20 {
		t.Error("MemoryBytes")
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
