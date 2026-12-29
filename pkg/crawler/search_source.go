package crawler

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"encoding/xml"
	"fmt"
	"log"
	"net/url"
	"strings"
	"time"

	"jobber/pkg/httputil"
)

const (
	maxRSSContentChars = 4000
)

var defaultPortalRSSKeywords = []string{
	"developer",
	"programmer",
	"web",
	"laravel",
	"react",
	"barista",
}

type SearchEngineSource struct {
	queries      []string
	serperAPIKey string
	client       *httputil.Client
}

// NewSearchEngineSource creates a SearchEngineSource using Serper JSON API (when key is set)
// or verified Indonesian job portal RSS search feeds when running without API keys.
func NewSearchEngineSource(queries []string, serperAPIKey string, client *httputil.Client) *SearchEngineSource {
	return &SearchEngineSource{
		queries:      queries,
		serperAPIKey: strings.TrimSpace(serperAPIKey),
		client:       client,
	}
}

func (s *SearchEngineSource) Name() string {
	if s.serperAPIKey != "" {
		return "Search Engine (Google Serper)"
	}
	return "Job Portal RSS (Disnakerja & LokerBlog)"
}

func (s *SearchEngineSource) Fetch(ctx context.Context) ([]RawPost, error) {
	var combined []RawPost
	if s.serperAPIKey != "" {
		serperPosts, err := s.fetchAllSerper(ctx)
		if err == nil {
			combined = append(combined, serperPosts...)
		}
	}
	rssQueries := s.queries
	if s.serperAPIKey != "" {
		// When Serper is active, queries are multi-word Google search phrases; use crisp single keywords for WordPress/Blogger RSS
		rssQueries = nil
	}
	rssPosts, err := s.fetchAllPortalRSSWithQueries(ctx, rssQueries)
	if err == nil {
		combined = append(combined, rssPosts...)
	}
	return combined, nil
}

func (s *SearchEngineSource) fetchAllSerper(ctx context.Context) ([]RawPost, error) {
	var allPosts []RawPost
	for _, query := range s.queries {
		select {
		case <-ctx.Done():
			return allPosts, ctx.Err()
		default:
		}

		trimmed := strings.TrimSpace(query)
		if trimmed == "" {
			continue
		}

		posts, err := s.fetchSerper(ctx, trimmed)
		if err != nil {
			log.Printf("Serper search failed for query %q: %v", trimmed, err)
			if isSerperQuotaOrAuthError(err) {
				log.Printf("Serper quota/auth exhausted; stopping further Serper calls for this cycle")
				break
			}
			continue
		}
		allPosts = append(allPosts, posts...)
	}
	return allPosts, nil
}

func isSerperQuotaOrAuthError(err error) bool {
	if err == nil {
		return false
	}
	msg := err.Error()
	return strings.Contains(msg, "status: 400") ||
		strings.Contains(msg, "status: 401") ||
		strings.Contains(msg, "status: 402") ||
		strings.Contains(msg, "status: 403")
}

func (s *SearchEngineSource) fetchAllPortalRSS(ctx context.Context) ([]RawPost, error) {
	return s.fetchAllPortalRSSWithQueries(ctx, s.queries)
}

func (s *SearchEngineSource) fetchAllPortalRSSWithQueries(ctx context.Context, queries []string) ([]RawPost, error) {
	feedTargets := buildPortalRSSFeedTargets(queries)
	var allPosts []RawPost

	for _, target := range feedTargets {
		select {
		case <-ctx.Done():
			return allPosts, ctx.Err()
		default:
		}

		data, _, err := s.client.GetBytes(ctx, target.url, httputil.MaxHTMLBytes)
		if err != nil {
			continue
		}

		posts, err := ParseJobRSS(data, target.sourceLabel)
		if err != nil {
			continue
		}
		allPosts = append(allPosts, posts...)
	}

	return allPosts, nil
}

type rssTarget struct {
	url         string
	sourceLabel string
}

func buildPortalRSSFeedTargets(configuredQueries []string) []rssTarget {
	var customFeedTargets []rssTarget
	var plainKeywords []string

	for _, q := range configuredQueries {
		trimmed := strings.TrimSpace(q)
		if trimmed == "" {
			continue
		}
		if strings.HasPrefix(trimmed, "http://") || strings.HasPrefix(trimmed, "https://") {
			customFeedTargets = append(customFeedTargets, rssTarget{
				url:         trimmed,
				sourceLabel: "Custom Job RSS",
			})
			continue
		}
		// Skip Google Dork operators and long multi-word Google phrases (> 2 words) in WordPress/Blogger RSS search mode
		if strings.Contains(trimmed, "site:") || strings.Contains(trimmed, " OR ") || len(strings.Fields(trimmed)) > 2 {
			continue
		}
		plainKeywords = append(plainKeywords, trimmed)
	}

	if len(customFeedTargets) > 0 && len(plainKeywords) == 0 {
		return customFeedTargets
	}

	if len(plainKeywords) == 0 {
		plainKeywords = defaultPortalRSSKeywords
	}

	seen := make(map[string]struct{})
	var targets []rssTarget
	addTarget := func(urlStr, label string) {
		if _, exists := seen[urlStr]; exists {
			return
		}
		seen[urlStr] = struct{}{}
		targets = append(targets, rssTarget{url: urlStr, sourceLabel: label})
	}

	for _, ct := range customFeedTargets {
		addTarget(ct.url, ct.sourceLabel)
	}

	// Include main latest feeds so fresh posts without exact keyword matches are still discovered
	addTarget("https://www.disnakerja.com/feed/", "Portal Disnakerja")
	addTarget("https://www.lokerblog.com/feeds/posts/default?alt=rss", "Portal LokerBlog")

	for _, kw := range plainKeywords {
		esc := url.QueryEscape(kw)
		addTarget(fmt.Sprintf("https://www.disnakerja.com/?s=%s&feed=rss2", esc), "Portal Disnakerja")
		addTarget(fmt.Sprintf("https://www.lokerblog.com/feeds/posts/default?alt=rss&q=%s", esc), "Portal LokerBlog")
	}

	return targets
}

type serperRequest struct {
	Query string `json:"q"`
	Gl    string `json:"gl,omitempty"`
	Hl    string `json:"hl,omitempty"`
	Tbs   string `json:"tbs,omitempty"`
	Num   int    `json:"num,omitempty"`
}

type serperOrganicItem struct {
	Title   string `json:"title"`
	Link    string `json:"link"`
	Snippet string `json:"snippet"`
}

type serperResponse struct {
	Organic []serperOrganicItem `json:"organic"`
}

func (s *SearchEngineSource) fetchSerper(ctx context.Context, query string) ([]RawPost, error) {
	reqPayload := serperRequest{
		Query: query,
		Gl:    "id",
		Hl:    "id",
		Tbs:   "qdr:m",
		Num:   10,
	}
	payloadBytes, err := json.Marshal(reqPayload)
	if err != nil {
		return nil, fmt.Errorf("failed to marshal serper request: %w", err)
	}

	headers := map[string]string{
		"X-API-KEY": s.serperAPIKey,
	}

	respBytes, err := s.client.PostJSON(ctx, "https://google.serper.dev/search", bytes.NewReader(payloadBytes), headers, httputil.MaxHTMLBytes)
	if err != nil {
		return nil, fmt.Errorf("serper request failed: %w", err)
	}

	posts, err := ParseSerperJSON(respBytes)
	if err != nil {
		return nil, err
	}

	// Unwrap google.com/goto?url=... redirects so Instagram/LinkedIn enrichers and dedup hashes see the real URL
	for i := range posts {
		if strings.Contains(strings.ToLower(posts[i].SourceURL), "google.com/goto") {
			if resolved, err := s.client.ResolveRedirectURL(ctx, posts[i].SourceURL); err == nil && resolved != "" && resolved != posts[i].SourceURL {
				posts[i].SourceURL = resolved
				posts[i].SourceName = detectSearchSourceName(resolved)
				idHash := fmt.Sprintf("%x", sha256.Sum256([]byte(resolved)))
				posts[i].ID = fmt.Sprintf("search:%s", idHash[:16])
			}
		}
	}

	return posts, nil
}

// ParseSerperJSON parses the JSON response from Serper.
func ParseSerperJSON(data []byte) ([]RawPost, error) {
	var resp serperResponse
	if err := json.Unmarshal(data, &resp); err != nil {
		return nil, fmt.Errorf("failed to unmarshal serper response: %w", err)
	}

	var posts []RawPost
	for _, item := range resp.Organic {
		combinedText := CleanText(fmt.Sprintf("%s\n%s", item.Title, item.Snippet))
		if combinedText == "" || item.Link == "" {
			continue
		}

		idHash := fmt.Sprintf("%x", sha256.Sum256([]byte(item.Link)))
		posts = append(posts, RawPost{
			ID:         fmt.Sprintf("search:%s", idHash[:16]),
			SourceName: detectSearchSourceName(item.Link),
			SourceURL:  item.Link,
			Text:       combinedText,
		})
	}

	return posts, nil
}

func detectSearchSourceName(link string) string {
	lower := strings.ToLower(link)
	switch {
	case strings.Contains(lower, "instagram.com"):
		return "Instagram (via Serper)"
	case strings.Contains(lower, "linkedin.com"):
		return "LinkedIn (via Serper)"
	case strings.Contains(lower, "threads.net"):
		return "Threads (via Serper)"
	case strings.Contains(lower, "jobstreet.com"):
		return "JobStreet (via Serper)"
	case strings.Contains(lower, "glints.com"):
		return "Glints (via Serper)"
	default:
		return "Search (Google Serper)"
	}
}

type rssChannel struct {
	Items []rssItem `xml:"item"`
}

type rssItem struct {
	Title          string `xml:"title"`
	Link           string `xml:"link"`
	PubDate        string `xml:"pubDate"`
	Description    string `xml:"description"`
	ContentEncoded string `xml:"http://purl.org/rss/1.0/modules/content/ encoded"`
}

func parseRSSDate(raw string) time.Time {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return time.Time{}
	}
	formats := []string{
		time.RFC1123Z,
		time.RFC1123,
		time.RFC822Z,
		time.RFC822,
		time.RFC3339,
	}
	for _, layout := range formats {
		if t, err := time.Parse(layout, trimmed); err == nil {
			return t
		}
	}
	return time.Time{}
}

type rssFeed struct {
	Channel rssChannel `xml:"channel"`
}

// ParseJobRSS parses standard RSS 2.0 feeds including full HTML content:encoded bodies and anchor links.
func ParseJobRSS(data []byte, sourceLabel string) ([]RawPost, error) {
	var feed rssFeed
	if err := xml.Unmarshal(data, &feed); err != nil {
		return nil, fmt.Errorf("failed to parse rss xml: %w", err)
	}

	if strings.TrimSpace(sourceLabel) == "" {
		sourceLabel = "Job Portal RSS"
	}

	var posts []RawPost
	for _, item := range feed.Channel.Items {
		link := strings.TrimSpace(item.Link)
		if link == "" {
			continue
		}

		rawBody := item.ContentEncoded
		if strings.TrimSpace(rawBody) == "" {
			rawBody = item.Description
		}

		bodyText := ExtractHTMLFragmentText(rawBody)
		if len(bodyText) > maxRSSContentChars {
			bodyText = bodyText[:maxRSSContentChars]
		}

		combinedText := strings.TrimSpace(fmt.Sprintf("%s\n%s", CleanText(item.Title), bodyText))
		if combinedText == "" {
			continue
		}

		idHash := fmt.Sprintf("%x", sha256.Sum256([]byte(link)))
		posts = append(posts, RawPost{
			ID:          fmt.Sprintf("rss:%s", idHash[:16]),
			SourceName:  sourceLabel,
			SourceURL:   link,
			Text:        combinedText,
			PublishedAt: parseRSSDate(item.PubDate),
		})
	}

	return posts, nil
}
