package eli5

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/veschin/bidlobot/internal/domain/summarize"
)

type fakeCompleter struct {
	completion summarize.Completion
	err        error
	system     string
	transcript string
}

func (f *fakeCompleter) Complete(_ context.Context, systemPrompt, transcript string) (summarize.Completion, error) {
	f.system = systemPrompt
	f.transcript = transcript
	return f.completion, f.err
}

type fakeContextSource struct {
	entries []summarize.Entry
}

func (f fakeContextSource) Context(int64, int, int) []summarize.Entry {
	return append([]summarize.Entry(nil), f.entries...)
}

type fakeResearcher struct {
	result ResearchResult
	called bool
}

func (f *fakeResearcher) Research(context.Context, summarize.Entry, string) (ResearchResult, error) {
	f.called = true
	return f.result, nil
}

func TestServiceExplainUsesReplyMessageWhenItIsMissingFromWindow(t *testing.T) {
	llm := &fakeCompleter{completion: summarize.Completion{Text: "Объяснение простыми словами."}}
	svc := NewService(fakeContextSource{entries: []summarize.Entry{
		{MsgID: 10, Name: "alice", TS: time.Unix(100, 0).UTC(), Text: "контекст до"},
	}}, llm, Config{}, nil)
	target := summarize.Entry{MsgID: 11, Name: "bob", TS: time.Unix(101, 0).UTC(), Text: "текст для объяснения"}

	got, err := svc.Explain(1, target, "что это и чем отличается от tmux?")
	if err != nil {
		t.Fatalf("Explain returned error: %v", err)
	}
	if got != "Объяснение простыми словами." {
		t.Fatalf("Explain output = %q", got)
	}
	if !strings.Contains(llm.transcript, "[TARGET] bob") || !strings.Contains(llm.transcript, "контекст до") {
		t.Fatalf("provider transcript lost target or context: %q", llm.transcript)
	}
	if !strings.Contains(llm.transcript, "что это и чем отличается от tmux?") {
		t.Fatalf("provider transcript lost the user question: %q", llm.transcript)
	}
}
func TestServiceExplainAddsResearchNotesToProviderPrompt(t *testing.T) {
	llm := &fakeCompleter{completion: summarize.Completion{Text: "Готово"}}
	researcher := &fakeResearcher{result: ResearchResult{
		Sources: []ResearchSource{{URL: "https://example.test/tern", Title: "Tern", Text: "Native terminal workspace"}},
	}}
	svc := NewService(fakeContextSource{}, llm, Config{Researcher: researcher}, nil)

	if _, err := svc.Explain(1, summarize.Entry{MsgID: 1, Text: "https://example.test/tern"}, "что это?"); err != nil {
		t.Fatalf("Explain returned error: %v", err)
	}
	if !researcher.called {
		t.Fatal("researcher was not called")
	}
	if !strings.Contains(llm.transcript, "Native terminal workspace") {
		t.Fatalf("provider transcript lost research notes: %q", llm.transcript)
	}
}

func TestServiceExplainRejectsEmptyProviderOutput(t *testing.T) {
	llm := &fakeCompleter{completion: summarize.Completion{Text: " \n\t"}}
	svc := NewService(fakeContextSource{}, llm, Config{}, nil)

	_, err := svc.Explain(1, summarize.Entry{MsgID: 1, Text: "текст"}, "")
	if !errors.Is(err, ErrProviderFailure) {
		t.Fatalf("error = %v, want ErrProviderFailure", err)
	}
}
