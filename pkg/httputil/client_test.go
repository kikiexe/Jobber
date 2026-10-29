package httputil

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestClient_GetBytes_Success(t *testing.T) {
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.WriteHeader(http.StatusOK)
		w.Write([]byte("<html><body>Hello World</body></html>"))
	}))
	defer ts.Close()

	client := NewClient(2 * time.Second)
	data, mimeType, err := client.GetBytes(context.Background(), ts.URL, MaxHTMLBytes)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	if string(data) != "<html><body>Hello World</body></html>" {
		t.Errorf("unexpected body: %s", string(data))
	}
	if mimeType != "text/html" {
		t.Errorf("expected text/html, got %s", mimeType)
	}
}

func TestClient_GetBytes_LimitReader(t *testing.T) {
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/plain")
		w.WriteHeader(http.StatusOK)
		w.Write([]byte("1234567890"))
	}))
	defer ts.Close()

	client := NewClient(2 * time.Second)
	data, _, err := client.GetBytes(context.Background(), ts.URL, 5)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	if len(data) != 5 || string(data) != "12345" {
		t.Errorf("expected 5 bytes '12345', got '%s'", string(data))
	}
}

func TestClient_GetBytes_Non2xx(t *testing.T) {
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusNotFound)
	}))
	defer ts.Close()

	client := NewClient(2 * time.Second)
	_, _, err := client.GetBytes(context.Background(), ts.URL, MaxHTMLBytes)
	if err == nil {
		t.Fatalf("expected error for 404 status, got nil")
	}
}

func TestClient_PostJSON(t *testing.T) {
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			t.Errorf("expected POST method, got %s", r.Method)
		}
		if r.Header.Get("X-Custom") != "test-value" {
			t.Errorf("missing custom header")
		}
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusOK)
		w.Write([]byte(`{"status":"ok"}`))
	}))
	defer ts.Close()

	client := NewClient(2 * time.Second)
	headers := map[string]string{"X-Custom": "test-value"}
	body := strings.NewReader(`{"query":"test"}`)
	data, err := client.PostJSON(context.Background(), ts.URL, body, headers, 1024)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	if string(data) != `{"status":"ok"}` {
		t.Errorf("unexpected response: %s", string(data))
	}
}
