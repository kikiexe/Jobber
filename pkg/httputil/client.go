package httputil

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"
)

const (
	DefaultTimeout   = 20 * time.Second
	MaxHTMLBytes     = 2 * 1024 * 1024 // 2 MB
	MaxImageBytes    = 8 * 1024 * 1024 // 8 MB
	DefaultUserAgent = "Mozilla/5.0"
)

type Client struct {
	httpClient *http.Client
	userAgent  string
}

// NewClient creates an HTTP client with specified timeout and browser-like user agent.
func NewClient(timeout time.Duration) *Client {
	if timeout <= 0 {
		timeout = DefaultTimeout
	}
	return &Client{
		httpClient: &http.Client{
			Timeout: timeout,
		},
		userAgent: DefaultUserAgent,
	}
}

// GetBytes sends a GET request with context, enforces maxBytes limit, and detects MIME type.
func (c *Client) GetBytes(ctx context.Context, targetURL string, maxBytes int64) ([]byte, string, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, targetURL, nil)
	if err != nil {
		return nil, "", fmt.Errorf("failed to create http request for %s: %w", targetURL, err)
	}

	req.Header.Set("User-Agent", c.userAgent)
	req.Header.Set("Accept", "*/*")

	resp, err := c.httpClient.Do(req)
	if err != nil {
		return nil, "", fmt.Errorf("failed to execute http request to %s: %w", targetURL, err)
	}
	defer resp.Body.Close()

	if resp.StatusCode < http.StatusOK || resp.StatusCode >= 300 {
		return nil, "", fmt.Errorf("http request to %s returned non-2xx status: %d", targetURL, resp.StatusCode)
	}

	limitReader := io.LimitReader(resp.Body, maxBytes)
	data, err := io.ReadAll(limitReader)
	if err != nil {
		return nil, "", fmt.Errorf("failed to read response body from %s: %w", targetURL, err)
	}

	mimeType := resp.Header.Get("Content-Type")
	if idx := strings.Index(mimeType, ";"); idx != -1 {
		mimeType = strings.TrimSpace(mimeType[:idx])
	}

	if mimeType == "" || mimeType == "application/octet-stream" {
		detected := http.DetectContentType(data)
		if detected != "application/octet-stream" {
			mimeType = detected
		} else {
			lowered := strings.ToLower(targetURL)
			if strings.HasSuffix(lowered, ".png") {
				mimeType = "image/png"
			} else if strings.HasSuffix(lowered, ".webp") {
				mimeType = "image/webp"
			} else if strings.HasSuffix(lowered, ".gif") {
				mimeType = "image/gif"
			} else {
				mimeType = "image/jpeg"
			}
		}
	}

	return data, mimeType, nil
}

// PostJSON sends an HTTP POST with JSON body and context.
func (c *Client) PostJSON(ctx context.Context, targetURL string, body io.Reader, headers map[string]string, maxBytes int64) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, targetURL, body)
	if err != nil {
		return nil, fmt.Errorf("failed to create post request: %w", err)
	}

	req.Header.Set("User-Agent", c.userAgent)
	req.Header.Set("Content-Type", "application/json")
	for k, v := range headers {
		req.Header.Set(k, v)
	}

	resp, err := c.httpClient.Do(req)
	if err != nil {
		return nil, fmt.Errorf("post request failed: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode < http.StatusOK || resp.StatusCode >= 300 {
		return nil, fmt.Errorf("http post returned non-2xx status: %d", resp.StatusCode)
	}

	limitReader := io.LimitReader(resp.Body, maxBytes)
	data, err := io.ReadAll(limitReader)
	if err != nil {
		return nil, fmt.Errorf("failed to read post response body: %w", err)
	}

	return data, nil
}

// ResolveRedirectURL performs a single non-following GET request and returns the Location header if redirected.
func (c *Client) ResolveRedirectURL(ctx context.Context, targetURL string) (string, error) {
	noRedirectClient := &http.Client{
		Timeout: c.httpClient.Timeout,
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, targetURL, nil)
	if err != nil {
		return targetURL, err
	}
	req.Header.Set("User-Agent", c.userAgent)

	resp, err := noRedirectClient.Do(req)
	if err != nil {
		return targetURL, err
	}
	defer resp.Body.Close()

	if resp.StatusCode >= 300 && resp.StatusCode < 400 {
		if loc := strings.TrimSpace(resp.Header.Get("Location")); loc != "" {
			return loc, nil
		}
	}
	return targetURL, nil
}
