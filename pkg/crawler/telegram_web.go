package crawler

import (
	"context"
	"fmt"
	"net/url"
	"regexp"
	"strings"
	"time"

	"jobber/pkg/httputil"

	"golang.org/x/net/html"
)

var (
	bgImageRegex       = regexp.MustCompile(`background-image:\s*url\(['"]?(https?://[^'"]+)['"]?\)`)
	instagramPostRegex = regexp.MustCompile(`(?i)instagram\.com/(?:[^/]+/)?(p|reel)/([A-Za-z0-9_-]+)`)
)

type TelegramWebSource struct {
	channelUsername string
	client          *httputil.Client
}

// NewTelegramWebSource creates a crawler source for public Telegram channel (t.me/s/<channel>).
func NewTelegramWebSource(channel string, client *httputil.Client) *TelegramWebSource {
	cleanChannel := strings.TrimPrefix(strings.TrimSpace(channel), "@")
	return &TelegramWebSource{
		channelUsername: cleanChannel,
		client:          client,
	}
}

func (s *TelegramWebSource) Name() string {
	return fmt.Sprintf("Telegram @%s", s.channelUsername)
}

func (s *TelegramWebSource) Fetch(ctx context.Context) ([]RawPost, error) {
	if s.channelUsername == "" {
		return nil, nil
	}

	targetURL := fmt.Sprintf("https://t.me/s/%s", url.PathEscape(s.channelUsername))
	bodyBytes, _, err := s.client.GetBytes(ctx, targetURL, httputil.MaxHTMLBytes)
	if err != nil {
		return nil, fmt.Errorf("failed to fetch telegram channel %s: %w", s.channelUsername, err)
	}

	return ParseTelegramChannelHTML(string(bodyBytes), s.channelUsername)
}

// ParseTelegramChannelHTML parses the HTML DOM of a t.me/s/<channel> page.
func ParseTelegramChannelHTML(htmlContent string, channelUsername string) ([]RawPost, error) {
	doc, err := html.Parse(strings.NewReader(htmlContent))
	if err != nil {
		return nil, fmt.Errorf("failed to parse html: %w", err)
	}

	var posts []RawPost
	var traverse func(*html.Node)
	traverse = func(n *html.Node) {
		if n.Type == html.ElementNode && n.Data == "div" {
			classVal := getAttr(n, "class")
			if strings.Contains(classVal, "tgme_widget_message") && !strings.Contains(classVal, "tgme_widget_message_wrap") {
				dataPost := getAttr(n, "data-post")
				if dataPost != "" {
					post := extractMessagePost(n, dataPost, channelUsername)
					if post.ID != "" && (strings.TrimSpace(post.Text) != "" || post.ImageURL != "") {
						posts = append(posts, post)
					}
				}
			}
		}
		for c := n.FirstChild; c != nil; c = c.NextSibling {
			traverse(c)
		}
	}
	traverse(doc)

	return posts, nil
}

func extractMessagePost(msgNode *html.Node, dataPost string, channelUsername string) RawPost {
	postID := fmt.Sprintf("tg:%s", dataPost)
	sourceURL := fmt.Sprintf("https://t.me/%s", dataPost)

	var textParts []string
	var imageURL string
	var publishedAt time.Time

	var walkMsg func(*html.Node)
	walkMsg = func(n *html.Node) {
		if n.Type == html.ElementNode {
			classVal := getAttr(n, "class")

			// Extract publish timestamp from <time datetime="...">
			if publishedAt.IsZero() && n.Data == "time" {
				if dt := strings.TrimSpace(getAttr(n, "datetime")); dt != "" {
					if parsed, err := time.Parse(time.RFC3339, dt); err == nil {
						publishedAt = parsed
					}
				}
			}

			// Check for photo background image
			if imageURL == "" && (strings.Contains(classVal, "tgme_widget_message_photo_wrap") || strings.Contains(classVal, "link_preview_image")) {
				styleVal := getAttr(n, "style")
				if matches := bgImageRegex.FindStringSubmatch(styleVal); len(matches) > 1 {
					imageURL = matches[1]
				}
			}

			// Text container
			if strings.Contains(classVal, "tgme_widget_message_text") {
				extracted := extractTextAndLinks(n)
				if strings.TrimSpace(extracted) != "" {
					textParts = append(textParts, extracted)
				}
			}
		}

		for c := n.FirstChild; c != nil; c = c.NextSibling {
			walkMsg(c)
		}
	}
	walkMsg(msgNode)

	combinedText := strings.TrimSpace(strings.Join(textParts, "\n\n"))

	return RawPost{
		ID:          postID,
		SourceName:  fmt.Sprintf("Telegram @%s", channelUsername),
		SourceURL:   sourceURL,
		Text:        combinedText,
		ImageURL:    imageURL,
		PublishedAt: publishedAt,
	}
}

// ExtractHTMLFragmentText parses an HTML snippet and returns clean text while preserving anchor href URLs.
func ExtractHTMLFragmentText(rawHTML string) string {
	if strings.TrimSpace(rawHTML) == "" {
		return ""
	}
	doc, err := html.Parse(strings.NewReader(rawHTML))
	if err != nil {
		return CleanText(rawHTML)
	}
	return strings.TrimSpace(extractTextAndLinks(doc))
}

func extractTextAndLinks(n *html.Node) string {
	var sb strings.Builder

	var walk func(*html.Node)
	walk = func(node *html.Node) {
		if node.Type == html.TextNode {
			sb.WriteString(node.Data)
		} else if node.Type == html.ElementNode {
			if node.Data == "div" && strings.Contains(getAttr(node, "class"), "CaptionComments") {
				return
			}
			switch node.Data {
			case "script", "style":
				return
			case "br", "p", "li", "tr", "h1", "h2", "h3", "h4":
				sb.WriteString("\n")
			case "a":
				href := getAttr(node, "href")
				anchorText := getInnerNodeText(node)
				if href != "" && !strings.Contains(anchorText, href) {
					sb.WriteString(fmt.Sprintf("%s (%s)", anchorText, href))
				} else {
					sb.WriteString(anchorText)
				}
				return // Already processed children inside getInnerNodeText
			}
		}
		for c := node.FirstChild; c != nil; c = c.NextSibling {
			walk(c)
		}
	}
	walk(n)

	return sb.String()
}

func getInnerNodeText(n *html.Node) string {
	var sb strings.Builder
	var walk func(*html.Node)
	walk = func(node *html.Node) {
		if node.Type == html.TextNode {
			sb.WriteString(node.Data)
		}
		for c := node.FirstChild; c != nil; c = c.NextSibling {
			walk(c)
		}
	}
	walk(n)
	return sb.String()
}

func getAttr(n *html.Node, attrName string) string {
	for _, a := range n.Attr {
		if a.Key == attrName {
			return a.Val
		}
	}
	return ""
}

const maxEnrichedPageChars = 3500

var skipWebEnrichHosts = []string{
	"instagram.com", "linkedin.com", "facebook.com", "fb.com",
	"threads.net", "twitter.com", "x.com", "tiktok.com", "google.com",
}

func shouldSkipWebEnrich(rawURL string) bool {
	lower := strings.ToLower(rawURL)
	if !strings.HasPrefix(lower, "http://") && !strings.HasPrefix(lower, "https://") {
		return true
	}
	for _, host := range skipWebEnrichHosts {
		if strings.Contains(lower, host) {
			return true
		}
	}
	return false
}

// EnrichPostIfNeeded fetches the public Instagram captioned embed page for Instagram post URLs,
// or fetches the full article text for regular web pages returned as short Google Serper snippets.
func EnrichPostIfNeeded(ctx context.Context, client *httputil.Client, post *RawPost) {
	if post == nil || client == nil {
		return
	}

	// 1. Instagram posts -> captioned embed (full caption + flyer image)
	if matches := instagramPostRegex.FindStringSubmatch(post.SourceURL); len(matches) >= 3 {
		embedURL := fmt.Sprintf("https://www.instagram.com/%s/%s/embed/captioned/", matches[1], matches[2])
		bodyBytes, _, err := client.GetBytes(ctx, embedURL, httputil.MaxHTMLBytes)
		if err != nil {
			return
		}
		caption, imgURL := ParseInstagramEmbedHTML(string(bodyBytes))
		if caption != "" {
			post.Text = strings.TrimSpace(fmt.Sprintf("%s\n\n%s", post.Text, caption))
		}
		if post.ImageURL == "" && imgURL != "" {
			post.ImageURL = imgURL
		}
		return
	}

	// 2. Regular web pages from Google Serper -> replace truncated "..." snippet with full page text
	if strings.HasPrefix(post.ID, "search:") && !shouldSkipWebEnrich(post.SourceURL) {
		bodyBytes, mimeType, err := client.GetBytes(ctx, post.SourceURL, httputil.MaxHTMLBytes)
		if err != nil || !strings.Contains(strings.ToLower(mimeType), "html") {
			return
		}
		fullText := ExtractWebPageText(string(bodyBytes))
		if len(fullText) >= 150 {
			if len(fullText) > maxEnrichedPageChars {
				fullText = fullText[:maxEnrichedPageChars]
			}
			headline := strings.TrimSpace(strings.SplitN(post.Text, "\n", 2)[0])
			if headline != "" && !strings.Contains(strings.ToLower(fullText), strings.ToLower(headline)) {
				post.Text = headline + "\n\n" + fullText
			} else {
				post.Text = fullText
			}
		}
	}
}

// ExtractWebPageText extracts clean readable job description text from an HTML page,
// preferring <article> or <main> and stripping nav, header, footer, script, and style noise.
func ExtractWebPageText(rawHTML string) string {
	doc, err := html.Parse(strings.NewReader(rawHTML))
	if err != nil {
		return ""
	}

	var findTag func(*html.Node, string) *html.Node
	findTag = func(n *html.Node, tag string) *html.Node {
		if n.Type == html.ElementNode && n.Data == tag {
			return n
		}
		for c := n.FirstChild; c != nil; c = c.NextSibling {
			if found := findTag(c, tag); found != nil {
				return found
			}
		}
		return nil
	}

	extractClean := func(root *html.Node) string {
		if root == nil {
			return ""
		}
		var sb strings.Builder
		var walk func(*html.Node)
		walk = func(n *html.Node) {
			if n.Type == html.TextNode {
				sb.WriteString(n.Data)
			} else if n.Type == html.ElementNode {
				switch n.Data {
				case "script", "style", "noscript", "svg", "nav", "header", "footer", "aside", "form", "iframe", "button":
					return
				case "br", "p", "div", "li", "tr", "h1", "h2", "h3", "h4", "section":
					sb.WriteString("\n")
				}
			}
			for c := n.FirstChild; c != nil; c = c.NextSibling {
				walk(c)
			}
		}
		walk(root)

		var lines []string
		for _, line := range strings.Split(sb.String(), "\n") {
			cleaned := CleanText(line)
			if cleaned != "" {
				lines = append(lines, cleaned)
			}
		}
		return strings.Join(lines, "\n")
	}

	for _, tag := range []string{"article", "main"} {
		if text := extractClean(findTag(doc, tag)); len(text) >= 150 {
			return text
		}
	}
	return extractClean(findTag(doc, "body"))
}

// ParseInstagramEmbedHTML extracts the full caption and primary flyer image URL from an Instagram embed/captioned page.
func ParseInstagramEmbedHTML(htmlContent string) (caption string, imageURL string) {
	doc, err := html.Parse(strings.NewReader(htmlContent))
	if err != nil {
		return "", ""
	}

	var walk func(*html.Node)
	walk = func(n *html.Node) {
		if n.Type == html.ElementNode {
			classVal := getAttr(n, "class")
			if imageURL == "" && n.Data == "img" && strings.Contains(classVal, "EmbeddedMediaImage") {
				imageURL = strings.TrimSpace(getAttr(n, "src"))
			}
			if caption == "" && n.Data == "div" && classVal == "Caption" {
				caption = strings.TrimSpace(extractTextAndLinks(n))
				return
			}
		}
		for c := n.FirstChild; c != nil; c = c.NextSibling {
			walk(c)
		}
	}
	walk(doc)

	return caption, imageURL
}
