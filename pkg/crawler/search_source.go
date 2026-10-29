package crawler

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"encoding/xml"
	"fmt"
	"net/url"
	"strings"

	"jobber/pkg/httputil"
)

const (
	maxRSSContentChars = 4000
)

var defaultPortalRSSKeywords = []string{
	"developer",
	"programmer",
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
	if s.serperAPIKey != "" {
		return s.fetchAllSerper(ctx)
	}
	return s.fetchAllPortalRSS(ctx)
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
			continue
		}
		allPosts = append(allPosts, posts...)
	}
	return allPosts, nil
}

func (s *SearchEngineSource) fetchAllPortalRSS(ctx context.Context) ([]RawPost, error) {
	feedTargets := buildPortalRSSFeedTargets(s.queries)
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
		// Skip Google Dork syntax operators in plain WordPress/Blogger RSS search mode
		if strings.Contains(trimmed, "site:") || strings.Contains(trimmed, " OR ") {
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

	targets := append([]rssTarget{}, customFeedTargets...)
	for _, kw := range plainKeywords {
		esc := url.QueryEscape(kw)
		targets = append(targets,
			rssTarget{
				url:         fmt.Sprintf("https://www.disnakerja.com/?s=%s&feed=rss2", esc),
				sourceLabel: "Portal Disnakerja",
			},
			rssTarget{
				url:         fmt.Sprintf("https://www.lokerblog.com/feeds/posts/default?alt=rss&q=%s", esc),
				sourceLabel: "Portal LokerBlog",
			},
		)
	}

	return targets
}

type serperRequest struct {
	Query string `json:"q"`
	Tbs   string `json:"tbs,omitempty"`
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
		Tbs:   "qdr:d",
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

	return ParseSerperJSON(respBytes)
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
			SourceName: "Search (Google Serper)",
			SourceURL:  item.Link,
			Text:       combinedText,
		})
	}

	return posts, nil
}

type rssChannel struct {
	Items []rssItem `xml:"item"`
}

type rssItem struct {
	Title          string `xml:"title"`
	Link           string `xml:"link"`
	Description    string `xml:"description"`
	ContentEncoded string `xml:"http://purl.org/rss/1.0/modules/content/ encoded"`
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
			ID:         fmt.Sprintf("rss:%s", idHash[:16]),
			SourceName: sourceLabel,
			SourceURL:  link,
			Text:       combinedText,
		})
	}

	return posts, nil
}
