package bot

import (
	"context"
	"errors"
	"strings"
	"time"

	"github.com/mymmrac/telego"
	th "github.com/mymmrac/telego/telegohandler"

	"github.com/veschin/bidlobot/internal/domain/eli5"
	"github.com/veschin/bidlobot/internal/domain/summarize"
	"github.com/veschin/bidlobot/internal/storage"
	"github.com/veschin/bidlobot/internal/text"
)

const (
	eli5Cooldown      = 5 * time.Second
	eli5PlaceholderTO = 15 * time.Second
	eli5EditTO        = 25 * time.Second
	eli5BodyLimit     = 3500
)

func eli5Predicate() th.Predicate {
	return func(_ context.Context, update telego.Update) bool {
		msg := update.Message
		if msg == nil || msg.ReplyToMessage == nil {
			return false
		}
		_, ok := parseEli5Request(msg.Text)
		return ok
	}
}

func parseEli5Request(raw string) (string, bool) {
	trimmed := strings.TrimSpace(raw)
	fields := strings.Fields(trimmed)
	if len(fields) == 0 || !strings.EqualFold(fields[0], "eli5") {
		return "", false
	}
	return strings.TrimSpace(trimmed[len(fields[0]):]), true
}
func isEli5RequestText(raw string) bool {
	_, ok := parseEli5Request(raw)
	return ok
}

func (a *App) handleEli5(_ *th.Context, msg telego.Message) error {
	if msg.ReplyToMessage == nil {
		return a.replyEli5(&msg, text.MsgEli5Usage)
	}
	if a.eli5 == nil || a.eli5Sender == nil {
		return a.replyEli5(&msg, text.MsgEli5NotConfigured)
	}

	target := eli5Entry(msg.ReplyToMessage)
	if target.Text == "" {
		return a.replyEli5(&msg, text.MsgEli5NoText)
	}
	question, _ := parseEli5Request(msg.Text)
	absChatID := storage.AbsChatID(msg.Chat.ID)
	if !a.eli5.TryAcquire(absChatID) {
		return a.replyEli5(&msg, text.MsgEli5Busy)
	}
	if !a.eli5.GlobalAllow() {
		a.eli5.Release(absChatID)
		return a.replyEli5(&msg, text.MsgEli5GlobalLimit)
	}

	pctx, pcancel := a.eli5.OpContext(eli5PlaceholderTO)
	placeholder, err := a.eli5Sender.SendMessage(pctx, &telego.SendMessageParams{
		ChatID:          telego.ChatID{ID: msg.Chat.ID},
		Text:            text.MsgEli5Working,
		ReplyParameters: &telego.ReplyParameters{MessageID: msg.MessageID},
	})
	pcancel()
	if err != nil || placeholder == nil {
		a.eli5.Release(absChatID)
		a.log.Warn("eli5 placeholder send failed", "abs_chat_id", absChatID, "error", err)
		return nil
	}

	signedChatID := msg.Chat.ID
	placeholderID := placeholder.MessageID
	a.eli5.Go(func() {
		defer a.eli5.Release(absChatID)
		body, explainErr := a.eli5.Explain(absChatID, target, question)
		final := composeEli5Message(body, explainErr)
		ectx, ecancel := a.eli5.OpContext(eli5EditTO)
		defer ecancel()
		if _, editErr := a.eli5Sender.EditMessageText(ectx, &telego.EditMessageTextParams{
			ChatID:    telego.ChatID{ID: signedChatID},
			MessageID: placeholderID,
			Text:      final,
		}); editErr != nil {
			a.log.Warn("eli5 result edit failed", "abs_chat_id", absChatID, "error", editErr)
		}
	})
	return nil
}

func eli5Entry(msg *telego.Message) summarize.Entry {
	body := msg.Text
	if body == "" {
		body = msg.Caption
	}
	return summarize.Entry{
		MsgID:  msg.MessageID,
		UserID: userID(msg.From),
		Name:   summarizeName(msg.From),
		TS:     time.Unix(msg.Date, 0).UTC(),
		Text:   body,
	}
}

func userID(u *telego.User) int64 {
	if u == nil {
		return 0
	}
	return u.ID
}

func composeEli5Message(body string, err error) string {
	if err != nil {
		switch {
		case errors.Is(err, eli5.ErrNoContext):
			return text.MsgEli5NoText
		case errors.Is(err, summarize.ErrTimeout):
			return text.ErrEli5Timeout
		default:
			return text.ErrEli5Provider
		}
	}
	body = strings.TrimSpace(body)
	if body == "" {
		return text.ErrEli5Provider
	}
	if r := []rune(body); len(r) > eli5BodyLimit {
		body = strings.TrimSpace(string(r[:eli5BodyLimit])) + "..."
	}
	return defuseMentions(body)
}

func (a *App) replyEli5(msg *telego.Message, body string) error {
	_, err := a.sender.SendMessage(context.Background(), &telego.SendMessageParams{
		ChatID:          telego.ChatID{ID: msg.Chat.ID},
		Text:            body,
		ReplyParameters: &telego.ReplyParameters{MessageID: msg.MessageID},
	})
	if err != nil {
		a.log.Warn("eli5 reply failed", "chat_id", msg.Chat.ID, "error", err)
	}
	return nil
}
