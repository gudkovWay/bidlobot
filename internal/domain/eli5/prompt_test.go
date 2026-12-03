package eli5

import (
	"strings"
	"testing"
	"time"

	"github.com/veschin/bidlobot/internal/domain/summarize"
)

func TestBuildPromptMarksTargetAndIncludesNearbyContext(t *testing.T) {
	entries := []summarize.Entry{
		{MsgID: 10, Name: "alice", TS: time.Unix(100, 0).UTC(), Text: "до вопроса"},
		{MsgID: 11, Name: "bob", TS: time.Unix(101, 0).UTC(), Text: "главное сообщение"},
		{MsgID: 12, Name: "carol", TS: time.Unix(102, 0).UTC(), Text: "после вопроса"},
	}

	prompt, ok := BuildPrompt(entries, 11, 4000, PromptContext{
		Question: "что это и чем отличается от tmux?",
		Research: "[SOURCE 1] Tern is a native terminal workspace.",
	})
	if !ok {
		t.Fatal("BuildPrompt returned ok=false for a non-empty context")
	}
	if !strings.Contains(prompt.SystemPrompt, "explain") {
		t.Fatalf("system prompt does not describe ELI5 behavior: %q", prompt.SystemPrompt)
	}
	for _, want := range []string{"[CONTEXT] alice", "[TARGET] bob", "[CONTEXT] carol", "главное сообщение", "что это и чем отличается от tmux?", "[SOURCE 1] Tern is a native terminal workspace."} {
		if !strings.Contains(prompt.Transcript, want) {
			t.Errorf("transcript missing %q: %q", want, prompt.Transcript)
		}
	}
}

func TestBuildPromptRejectsMissingTarget(t *testing.T) {
	_, ok := BuildPrompt([]summarize.Entry{{MsgID: 1, Text: "other"}}, 99, 4000, PromptContext{})
	if ok {
		t.Fatal("BuildPrompt must reject a context without the target")
	}
}
