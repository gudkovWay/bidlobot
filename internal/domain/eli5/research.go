package eli5

import (
	"context"
	"errors"
	"fmt"
	"html"
	"io"
	"net"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"time"

	"github.com/veschin/bidlobot/internal/domain/summarize"
)

const (
	defaultResearchMaxPages = 4
	defaultResearchMaxBytes = 512 << 10
	defaultResearchTimeout  = 15 * time.Second
	defaultSearchURL        = "https://html.duckduckgo.com/html/?q=%s"
	maxResearchChars        = 12000
)

var urlPattern = regexp.MustCompile(`https?://[^\s<>"']+`)
var hrefPattern = regexp.MustCompile(`(?is)<a\b[^>]*href=["']([^"']+)["'][^>]*>(.*?)</a>`)
var tagPattern = regexp.MustCompile(`(?is)<[^>]+>`)
var commentPattern = regexp.MustCompile(`(?is)<!--.*?-->`)
var scriptPattern = regexp.MustCompile(`(?is)<(?:script|style|noscript|svg)\b[^>]*>.*?</(?:script|style|noscript|svg)>`)
var metaDescriptionPattern = regexp.MustCompile(`(?is)<meta\b[^>]*name=["']description["'][^>]*content=["']([^"']+)["'][^>]*>`)
var titlePattern = regexp.MustCompile(`(?is)<title[^>]*>(.*?)</title>`)

type ResearchConfig struct {
	Client            *http.Client
	SearchURL         string
	SearchEnabled     bool
	MaxPages          int
	MaxPageBytes      int64
	Timeout           time.Duration
	AllowPrivateHosts bool
}

type ResearchSource struct {
	URL   string
	Title string
	Text  string
}

type ResearchResult struct {
	Sources []ResearchSource
}

func (r ResearchResult) Text() string {
	var b strings.Builder
	for i, source := range r.Sources {
		if i > 0 {
			b.WriteByte('\n')
		}
		b.WriteString("[SOURCE ")
		b.WriteString(fmt.Sprintf("%d", i+1))
		b.WriteString("] ")
		if source.Title != "" {
			b.WriteString(source.Title)
			b.WriteString("\n")
		}
		b.WriteString("URL: ")
		b.WriteString(source.URL)
		b.WriteByte('\n')
		b.WriteString(source.Text)
	}
	return truncateRunes(b.String(), maxResearchChars)
}

type Researcher interface {
	Research(ctx context.Context, target summarize.Entry, question string) (ResearchResult, error)
}

type HTTPResearcher struct {
	client            *http.Client
	searchURL         string
	maxPages          int
	maxPageBytes      int64
	timeout           time.Duration
	allowPrivateHosts bool
}

func NewHTTPResearcher(cfg ResearchConfig) *HTTPResearcher {
	client := cfg.Client
	if client == nil {
		client = &http.Client{}
	}
	searchURL := cfg.SearchURL
	if cfg.SearchEnabled && searchURL == "" {
		searchURL = defaultSearchURL
	}
	maxPages := cfg.MaxPages
	if maxPages <= 0 {
		maxPages = defaultResearchMaxPages
	}
	maxBytes := cfg.MaxPageBytes
	if maxBytes <= 0 {
		maxBytes = defaultResearchMaxBytes
	}
	timeout := cfg.Timeout
	if timeout <= 0 {
		timeout = defaultResearchTimeout
	}
	return &HTTPResearcher{
		client:            client,
		searchURL:         searchURL,
		maxPages:          maxPages,
		maxPageBytes:      maxBytes,
		timeout:           timeout,
		allowPrivateHosts: cfg.AllowPrivateHosts,
	}
}

func (r *HTTPResearcher) Research(ctx context.Context, target summarize.Entry, question string) (ResearchResult, error) {
	ctx, cancel := context.WithTimeout(ctx, r.timeout)
	defer cancel()

	queue := extractURLs(target.Text)
	if len(queue) == 0 && strings.TrimSpace(question) == "" {
		return ResearchResult{}, nil
	}
	if len(queue) == 0 && strings.TrimSpace(question) != "" {
		queue = append(queue, r.search(ctx, question)...)
	}

	visited := make(map[string]struct{})
	result := ResearchResult{}
	for len(queue) > 0 && len(result.Sources) < r.maxPages {
		candidate := queue[0]
		queue = queue[1:]
		candidate = normalizeURL(candidate)
		if candidate == "" {
			continue
		}
		if _, ok := visited[candidate]; ok {
			continue
		}
		visited[candidate] = struct{}{}

		page, err := r.fetch(ctx, candidate)
		if err != nil {
			continue
		}
		result.Sources = append(result.Sources, ResearchSource{
			URL:   candidate,
			Title: page.title,
			Text:  page.text,
		})
		if len(result.Sources) == 1 {
			queue = append(selectRelatedLinks(candidate, page.links), queue...)
			if strings.TrimSpace(question) != "" {
				queue = append(queue, r.search(ctx, question+" "+page.title)...)
			}
		}
	}

	if len(result.Sources) == 0 {
		return result, errors.New("eli5 research: no public source could be fetched")
	}
	return result, nil
}

type fetchedPage struct {
	title string
	text  string
	links []string
}

func (r *HTTPResearcher) fetch(ctx context.Context, rawURL string) (fetchedPage, error) {
	parsed, err := url.Parse(rawURL)
	if err != nil {
		return fetchedPage{}, err
	}
	if err := r.validateURL(ctx, parsed); err != nil {
		return fetchedPage{}, err
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, parsed.String(), nil)
	if err != nil {
		return fetchedPage{}, err
	}
	req.Header.Set("User-Agent", "BidloBot/eli5-research")
	client := *r.client
	client.Timeout = r.timeout
	client.CheckRedirect = func(req *http.Request, _ []*http.Request) error {
		return r.validateURL(req.Context(), req.URL)
	}
	resp, err := client.Do(req)
	if err != nil {
		return fetchedPage{}, err
	}
	defer resp.Body.Close()
	if resp.StatusCode < http.StatusOK || resp.StatusCode >= http.StatusMultipleChoices {
		return fetchedPage{}, fmt.Errorf("eli5 research: http status %d", resp.StatusCode)
	}
	contentType := strings.ToLower(resp.Header.Get("Content-Type"))
	if contentType != "" && !strings.Contains(contentType, "text/html") && !strings.Contains(contentType, "text/plain") {
		return fetchedPage{}, fmt.Errorf("eli5 research: unsupported content type %q", contentType)
	}
	body, err := readLimited(resp.Body, r.maxPageBytes)
	if err != nil {
		return fetchedPage{}, err
	}
	if strings.Contains(contentType, "text/plain") {
		return fetchedPage{text: strings.TrimSpace(string(body))}, nil
	}
	return parseHTMLPage(string(body)), nil
}

func (r *HTTPResearcher) search(ctx context.Context, query string) []string {
	if r.searchURL == "" {
		return nil
	}
	searchURL := fmt.Sprintf(r.searchURL, url.QueryEscape(strings.TrimSpace(query)))
	page, err := r.fetch(ctx, searchURL)
	if err != nil {
		return nil
	}
	out := make([]string, 0, 5)
	for _, link := range page.links {
		parsed, err := url.Parse(link)
		if err != nil {
			continue
		}
		if strings.Contains(strings.ToLower(parsed.Hostname()), "duckduckgo.com") {
			link = parsed.Query().Get("uddg")
		}
		if normalized := normalizeURL(link); normalized != "" {
			out = append(out, normalized)
		}
		if len(out) == 5 {
			break
		}
	}
	return out
}

func (r *HTTPResearcher) validateURL(ctx context.Context, parsed *url.URL) error {
	if parsed == nil || (parsed.Scheme != "http" && parsed.Scheme != "https") || parsed.Hostname() == "" {
		return errors.New("eli5 research: only public http(s) URLs are allowed")
	}
	if r.allowPrivateHosts {
		return nil
	}
	ips, err := net.DefaultResolver.LookupIP(ctx, "ip", parsed.Hostname())
	if err != nil {
		return fmt.Errorf("eli5 research: resolve host: %w", err)
	}
	for _, ip := range ips {
		if isPrivateIP(ip) {
			return errors.New("eli5 research: private or local host rejected")
		}
	}
	return nil
}

func parseHTMLPage(raw string) fetchedPage {
	withoutUnsafe := scriptPattern.ReplaceAllString(commentPattern.ReplaceAllString(raw, " "), " ")
	title := ""
	if match := titlePattern.FindStringSubmatch(withoutUnsafe); len(match) > 1 {
		title = cleanText(match[1])
	}
	if match := metaDescriptionPattern.FindStringSubmatch(withoutUnsafe); len(match) > 1 {
		meta := cleanText(match[1])
		if meta != "" {
			withoutUnsafe += "\n" + meta
		}
	}
	text := cleanText(tagPattern.ReplaceAllString(withoutUnsafe, " "))
	if len([]rune(text)) > 12000 {
		text = string([]rune(text)[:12000]) + "..."
	}
	links := make([]string, 0)
	for _, match := range hrefPattern.FindAllStringSubmatch(withoutUnsafe, -1) {
		if len(match) > 1 {
			links = append(links, html.UnescapeString(strings.TrimSpace(match[1])))
		}
	}
	return fetchedPage{title: title, text: text, links: links}
}

func cleanText(raw string) string {
	raw = html.UnescapeString(raw)
	return strings.Join(strings.Fields(raw), " ")
}
func truncateRunes(s string, max int) string {
	if max <= 0 {
		return ""
	}
	runes := []rune(s)
	if len(runes) <= max {
		return s
	}
	return string(runes[:max]) + "..."
}

func readLimited(body io.Reader, limit int64) ([]byte, error) {
	data, err := io.ReadAll(io.LimitReader(body, limit+1))
	if err != nil {
		return nil, err
	}
	if int64(len(data)) > limit {
		return nil, errors.New("eli5 research: page exceeds size limit")
	}
	return data, nil
}

func extractURLs(text string) []string {
	matches := urlPattern.FindAllString(text, -1)
	out := make([]string, 0, len(matches))
	for _, match := range matches {
		if normalized := normalizeURL(match); normalized != "" {
			out = append(out, normalized)
		}
	}
	return out
}

func normalizeURL(raw string) string {
	raw = strings.TrimRight(raw, ".,;:!?)]}")
	parsed, err := url.Parse(raw)
	if err != nil || parsed.Scheme == "" || parsed.Host == "" {
		return ""
	}
	return parsed.String()
}

func selectRelatedLinks(base string, links []string) []string {
	baseURL, err := url.Parse(base)
	if err != nil {
		return nil
	}
	out := make([]string, 0, 3)
	for _, link := range links {
		parsed, err := url.Parse(link)
		if err != nil {
			continue
		}
		if !parsed.IsAbs() {
			parsed = baseURL.ResolveReference(parsed)
		}
		if parsed.Scheme != "http" && parsed.Scheme != "https" {
			continue
		}
		if !sameResearchDomain(baseURL.Hostname(), parsed.Hostname()) {
			continue
		}
		path := strings.ToLower(parsed.Path)
		if strings.Contains(path, "docs") || strings.Contains(path, "guide") || strings.Contains(path, "manual") || strings.Contains(path, "reference") || strings.Contains(path, "tern") {
			out = append(out, parsed.String())
		}
		if len(out) == 3 {
			break
		}
	}
	return out
}

func sameResearchDomain(left, right string) bool {
	left = strings.ToLower(strings.TrimPrefix(left, "www."))
	right = strings.ToLower(strings.TrimPrefix(right, "www."))
	return left == right || strings.HasSuffix(right, "."+left) || strings.HasSuffix(left, "."+right)
}

func isPrivateIP(ip net.IP) bool {
	return ip.IsLoopback() || ip.IsPrivate() || ip.IsLinkLocalUnicast() || ip.IsUnspecified() || ip.IsMulticast()
}
