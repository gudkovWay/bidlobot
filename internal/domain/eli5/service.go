package eli5

import (
	"context"
	"errors"
	"log/slog"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/veschin/bidlobot/internal/domain/summarize"
)

var (
	ErrProviderFailure = errors.New("eli5: provider failure")
	ErrNoContext       = errors.New("eli5: no context")
)

type ContextSource interface {
	Context(absChatID int64, targetMsgID, radius int) []summarize.Entry
}

type Completer interface {
	Complete(ctx context.Context, systemPrompt, transcript string) (summarize.Completion, error)
}

type Config struct {
	ContextRadius     int
	InputBudgetTokens int
	CallTimeout       time.Duration
	GlobalMaxCalls    int
	GlobalWindow      time.Duration
	Researcher        Researcher
}

const (
	defaultContextRadius     = 8
	defaultInputBudgetTokens = 16_000
	defaultCallTimeout       = 120 * time.Second
	defaultGlobalMaxCalls    = 40
	defaultGlobalWindow      = time.Hour
)

type Service struct {
	source     ContextSource
	llm        Completer
	researcher Researcher
	log        *slog.Logger

	contextRadius int
	inputBudget   int
	callTimeout   time.Duration

	appCtx context.Context
	wg     *sync.WaitGroup

	mu      sync.Mutex
	running map[int64]struct{}
	gmu     sync.Mutex
	gcalls  []time.Time
	gmax    int
	gwindow time.Duration
}

func NewService(source ContextSource, llm Completer, cfg Config, log *slog.Logger) *Service {
	if log == nil {
		log = slog.Default()
	}
	if cfg.ContextRadius <= 0 {
		cfg.ContextRadius = defaultContextRadius
	}
	if cfg.InputBudgetTokens <= 0 {
		cfg.InputBudgetTokens = defaultInputBudgetTokens
	}
	if cfg.CallTimeout <= 0 {
		cfg.CallTimeout = defaultCallTimeout
	}
	if cfg.GlobalMaxCalls <= 0 {
		cfg.GlobalMaxCalls = defaultGlobalMaxCalls
	}
	if cfg.GlobalWindow <= 0 {
		cfg.GlobalWindow = defaultGlobalWindow
	}
	return &Service{
		source:        source,
		llm:           llm,
		researcher:    cfg.Researcher,
		log:           log,
		contextRadius: cfg.ContextRadius,
		inputBudget:   cfg.InputBudgetTokens,
		callTimeout:   cfg.CallTimeout,
		appCtx:        context.Background(),
		running:       make(map[int64]struct{}),
		gmax:          cfg.GlobalMaxCalls,
		gwindow:       cfg.GlobalWindow,
	}
}

func (s *Service) SetAppContext(ctx context.Context) { s.appCtx = ctx }

func (s *Service) AttachWaitGroup(wg *sync.WaitGroup) { s.wg = wg }

func (s *Service) OpContext(timeout time.Duration) (context.Context, context.CancelFunc) {
	return context.WithTimeout(s.appCtx, timeout)
}

func (s *Service) TryAcquire(absChatID int64) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, ok := s.running[absChatID]; ok {
		return false
	}
	s.running[absChatID] = struct{}{}
	return true
}

func (s *Service) Release(absChatID int64) {
	s.mu.Lock()
	delete(s.running, absChatID)
	s.mu.Unlock()
}

func (s *Service) GlobalAllow() bool {
	now := time.Now()
	s.gmu.Lock()
	defer s.gmu.Unlock()
	cutoff := now.Add(-s.gwindow)
	kept := s.gcalls[:0]
	for _, calledAt := range s.gcalls {
		if calledAt.After(cutoff) {
			kept = append(kept, calledAt)
		}
	}
	s.gcalls = kept
	if len(s.gcalls) >= s.gmax {
		return false
	}
	s.gcalls = append(s.gcalls, now)
	return true
}
func (s *Service) Explain(absChatID int64, target summarize.Entry, question string) (string, error) {
	if strings.TrimSpace(target.Text) == "" {
		return "", ErrNoContext
	}
	if s.source == nil || s.llm == nil {
		return "", ErrProviderFailure
	}

	ctx, cancel := context.WithTimeout(s.appCtx, s.callTimeout)
	defer cancel()

	entries := s.source.Context(absChatID, target.MsgID, s.contextRadius)
	found := false
	for i := range entries {
		if entries[i].MsgID == target.MsgID {
			entries[i] = target
			found = true
			break
		}
	}
	if !found {
		entries = append(entries, target)
		sort.SliceStable(entries, func(i, j int) bool {
			if entries[i].TS.Equal(entries[j].TS) {
				return entries[i].MsgID < entries[j].MsgID
			}
			return entries[i].TS.Before(entries[j].TS)
		})
	}

	research := ""
	if s.researcher != nil {
		result, researchErr := s.researcher.Research(ctx, target, question)
		if researchErr != nil {
			s.log.Warn("eli5 research failed", "error", researchErr)
		} else {
			research = result.Text()
		}
	}

	prompt, ok := BuildPrompt(entries, target.MsgID, s.inputBudget, PromptContext{
		Question: question,
		Research: research,
	})
	if !ok {
		return "", ErrNoContext
	}

	completion, err := s.llm.Complete(ctx, prompt.SystemPrompt, prompt.Transcript)
	if err != nil {
		return "", err
	}
	body := strings.TrimSpace(completion.Text)
	if body == "" {
		return "", ErrProviderFailure
	}
	return body, nil
}

func (s *Service) Go(fn func()) {
	if s.wg != nil {
		s.wg.Add(1)
	}
	go func() {
		defer func() {
			if s.wg != nil {
				s.wg.Done()
			}
			if recovered := recover(); recovered != nil {
				s.log.Error("eli5 goroutine panic", "panic", recovered)
			}
		}()
		fn()
	}()
}
