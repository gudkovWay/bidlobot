package eli5

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/veschin/bidlobot/internal/domain/summarize"
)

func TestHTTPResearcherFetchesTargetAndRelatedDocs(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/":
			_, _ = w.Write([]byte(`<html><head><title>Tern</title><meta name="description" content="Native terminal workspace"></head><body><p>Tern keeps sessions alive.</p><a href="/docs">Docs</a></body></html>`))
		case "/docs":
			_, _ = w.Write([]byte(`<html><head><title>Tern docs</title></head><body><p>The daemon restores panes after reconnect.</p></body></html>`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()
	r := NewHTTPResearcher(ResearchConfig{
		AllowPrivateHosts: true,
		Client:            server.Client(),
		SearchURL:         "",
		MaxPages:          2,
		MaxPageBytes:      16 << 10,
	})
	result, err := r.Research(context.Background(), summarize.Entry{Text: server.URL}, "что это такое?")
	if err != nil {
		t.Fatalf("Research returned error: %v", err)
	}
	if len(result.Sources) != 2 {
		t.Fatalf("sources = %d, want target plus related docs", len(result.Sources))
	}
	joined := result.Text()
	for _, want := range []string{"Native terminal workspace", "Tern keeps sessions alive", "The daemon restores panes"} {
		if !strings.Contains(joined, want) {
			t.Errorf("research text missing %q: %q", want, joined)
		}
	}
}

func TestHTTPResearcherRejectsUnsupportedTargetScheme(t *testing.T) {
	r := NewHTTPResearcher(ResearchConfig{})
	_, err := r.Research(context.Background(), summarize.Entry{Text: "file:///etc/passwd"}, "что это?")
	if err == nil {
		t.Fatal("Research must reject non-http target URLs")
	}
}
