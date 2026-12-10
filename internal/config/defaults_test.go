package config

import "testing"

func TestVulhubDefaults(t *testing.T) {
	s, err := Load(Options{Config: "/nonexistent.toml"}, map[string]string{"HOME": "/home/u"})
	if err != nil {
		t.Fatal(err)
	}
	if s.VulhubDir != "/home/u/.local/share/vuldeploy/vulhub" {
		t.Errorf("VulhubDir = %q", s.VulhubDir)
	}
	if s.VulhubRepo != DefaultVulhubRepo {
		t.Errorf("VulhubRepo = %q", s.VulhubRepo)
	}
	s, err = Load(Options{Config: "/nonexistent.toml"}, map[string]string{
		"HOME": "/home/u", "XDG_DATA_HOME": "/data", "VULDEPLOY_VULHUB_REPO": "file:///mirror"})
	if err != nil {
		t.Fatal(err)
	}
	if s.VulhubDir != "/data/vuldeploy/vulhub" || s.VulhubRepo != "file:///mirror" {
		t.Errorf("got %q, %q", s.VulhubDir, s.VulhubRepo)
	}
}
