package bot

import (
	"context"
	"log/slog"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/mymmrac/telego"
	th "github.com/mymmrac/telego/telegohandler"

	"github.com/veschin/bidlobot/internal/domain/eli5"
	"github.com/veschin/bidlobot/internal/domain/summarize"
	"github.com/veschin/bidlobot/internal/testutil"
)

func TestEli5PredicateRequiresExactReplyCommand(t *testing.T) {
	pred := eli5Predicate()
	base := telego.Message{
		Chat:           telego.Chat{Type: telego.ChatTypeSupergroup},
		ReplyToMessage: &telego.Message{MessageID: 42, Text: "разобраться"},
	}
	for _, tc := range []struct {
		name string
		text string
		want bool
	}{
		{name: "lowercase", text: "eli5", want: true},
		{name: "uppercase", text: "ELI5", want: true},
		{name: "with extra words", text: "eli5 пожалуйста", want: false},
		{name: "without reply", text: "eli5", want: false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			msg := base
			msg.Text = tc.text
			if tc.name == "without reply" {
				msg.ReplyToMessage = nil
			}
			if got := pred(context.Background(), telego.Update{Message: &msg}); got != tc.want {
				t.Fatalf("predicate(%q) = %v, want %v", tc.text, got, tc.want)
			}
		})
	}
}

type eli5TestAPI struct {
	*testutil.MockAPI
	mu    sync.Mutex
	edits []*telego.EditMessageTextParams
}

func (a *eli5TestAPI) EditMessageText(ctx context.Context, params *telego.EditMessageTextParams) (*telego.Message, error) {
	a.mu.Lock()
	a.edits = append(a.edits, params)
	a.mu.Unlock()
	return a.MockAPI.EditMessageText(ctx, params)
}

func (a *eli5TestAPI) lastEdit() *telego.EditMessageTextParams {
	a.mu.Lock()
	defer a.mu.Unlock()
	if len(a.edits) == 0 {
		return nil
	}
	return a.edits[len(a.edits)-1]
}

type botELI5Completer struct{}

func (botELI5Completer) Complete(context.Context, string, string) (summarize.Completion, error) {
	return summarize.Completion{Text: "Это означает: система делает ровно то, что нужно новичку понять."}, nil
}

func TestHandleEli5RepliesWithExplanation(t *testing.T) {
	buf := summarize.NewBuffer(summarize.BufferConfig{})
	summarizeSvc := summarize.NewService(buf, nil, summarize.Config{}, nil)
	summarizeSvc.Record(-100, summarize.Entry{MsgID: 42, Name: "alice", TS: time.Unix(100, 0).UTC(), Text: "оригинальный технический текст"})
	eli5Svc := eli5.NewService(summarizeSvc, botELI5Completer{}, eli5.Config{}, slog.Default())
	api := &eli5TestAPI{MockAPI: testutil.NewMockAPI()}
	a := &App{log: slog.Default(), eli5: eli5Svc, eli5Sender: api}
	msg := telego.Message{
		MessageID: 99,
		Chat:      telego.Chat{ID: -100, Type: telego.ChatTypeSupergroup},
		Text:      "eli5",
		ReplyToMessage: &telego.Message{
			MessageID: 42,
			From:      &telego.User{ID: 7, Username: "alice"},
			Date:      100,
			Text:      "оригинальный технический текст",
		},
	}

	if err := a.handleEli5(nil, msg); err != nil {
		t.Fatalf("handleEli5 returned error: %v", err)
	}
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if edit := api.lastEdit(); edit != nil {
			if !strings.Contains(edit.Text, "Это означает") {
				t.Fatalf("edited reply = %q", edit.Text)
			}
			if edit.ChatID.ID != msg.Chat.ID || edit.MessageID == 0 {
				t.Fatalf("edit target = %+v", edit)
			}
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatal("ELI5 result was not edited into the placeholder")
}

var _ th.Predicate = eli5Predicate()
