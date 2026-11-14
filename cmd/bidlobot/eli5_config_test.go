package main

import "testing"

func TestLoadConfig_ELI5ModelDefaultsToDeepSeek41Flash(t *testing.T) {
	t.Setenv("ELI5_PI_MODEL", "")
	cfg := loadConfig()
	if cfg.ELI5PIModel != "deepseek/deepseek-v4.1-flash" {
		t.Fatalf("ELI5PIModel = %q, want deepseek/deepseek-v4.1-flash", cfg.ELI5PIModel)
	}
}
