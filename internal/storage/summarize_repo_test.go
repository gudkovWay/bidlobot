package storage

import (
	"context"
	"path/filepath"
	"testing"
	"time"

	"github.com/veschin/bidlobot/internal/domain/summarize"
)

func TestSummarizeRepoRoundTripAndReopen(t *testing.T) {
	path := filepath.Join(t.TempDir(), "summarize.db")
	ctx := context.Background()
	base := time.Now().UTC().Add(-time.Hour)

	repo, err := NewSummarizeRepo(path)
	if err != nil {
		t.Fatal(err)
	}
	rows := []summarize.Row{
		{AbsChatID: 100, Entry: summarize.Entry{MsgID: 1, UserID: 7, Name: "alice", TS: base, Text: "first"}},
		{AbsChatID: 100, Entry: summarize.Entry{MsgID: 2, UserID: 8, Name: "bob", TS: base.Add(time.Minute), Text: "second"}},
	}
	if err := repo.AppendRows(ctx, rows); err != nil {
		t.Fatal(err)
	}
	if err := repo.Close(); err != nil {
		t.Fatal(err)
	}

	reopened, err := NewSummarizeRepo(path)
	if err != nil {
		t.Fatal(err)
	}
	defer reopened.Close()
	got, err := reopened.LoadRecent(ctx, base.Add(-time.Minute))
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 || got[0].Text != "first" || got[1].Text != "second" {
		t.Fatalf("reopened rows = %+v", got)
	}
	if got[0].AbsChatID != 100 || got[1].Name != "bob" {
		t.Fatalf("reopened metadata = %+v", got)
	}
}

func TestSummarizeRepoPruneTTL(t *testing.T) {
	repo := func() *SummarizeRepo {
		r, err := NewSummarizeRepo(filepath.Join(t.TempDir(), "summarize.db"))
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = r.Close() })
		return r
	}()
	ctx := context.Background()
	base := time.Now().UTC()
	if err := repo.AppendRows(ctx, []summarize.Row{
		{AbsChatID: 1, Entry: summarize.Entry{TS: base.Add(-2 * time.Hour), Text: "old"}},
		{AbsChatID: 1, Entry: summarize.Entry{TS: base, Text: "fresh"}},
	}); err != nil {
		t.Fatal(err)
	}
	removed, err := repo.Prune(ctx, base.Add(-time.Hour), 0, 0, 0)
	if err != nil {
		t.Fatal(err)
	}
	if removed != 1 {
		t.Fatalf("removed = %d, want 1", removed)
	}
}
