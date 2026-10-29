package crawler

import (
	"context"
	"fmt"
	"net/url"
	"regexp"
	"strings"

	"jobber/pkg/httputil"

	"golang.org/x/net/html"
)

var (
	bgImageRegex = regexp.MustCompile(`background-image:\s*url\(['"]?(https?://[^'"]+)['"]?\)`)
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

	var walkMsg func(*html.Node)
	walkMsg = func(n *html.Node) {
		if n.Type == html.ElementNode {
			classVal := getAttr(n, "class")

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
		ID:         postID,
		SourceName: fmt.Sprintf("Telegram @%s", channelUsername),
		SourceURL:  sourceURL,
		Text:       combinedText,
		ImageURL:   imageURL,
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
