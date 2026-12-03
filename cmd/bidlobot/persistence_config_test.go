package main

import (
	"strings"
	"testing"
)

func TestLoadConfigReadsSummarizePersistence(t *testing.T) {
	t.Setenv("SUMMARIZE_PERSIST", "1")
	t.Setenv("SUMMARIZE_PERSIST_TTL", "24h")
	cfg := loadConfig()
	if !cfg.SummarizePersist || cfg.SummarizePersistTTLRaw != "24h" || cfg.SummarizePersistTTL.String() != "24h0m0s" {
		t.Fatalf("persistence config = %+v", cfg)
	}
}

func TestConfigRejectsInvalidSummarizePersistenceTTL(t *testing.T) {
	cfg := Config{
		Token:                  validToken,
		DBPath:                 t.TempDir(),
		LogLevel:               "info",
		BotOwnerID:             123456789,
		SummarizePersist:       true,
		SummarizePersistTTLRaw: "10m",
	}
	if err := cfg.Validate(); err == nil || !strings.Contains(err.Error(), "SUMMARIZE_PERSIST_TTL") {
		t.Fatalf("invalid persistence TTL error = %v", err)
	}
}
