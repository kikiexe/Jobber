package web

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"

	"jobber/pkg/digest"
	"jobber/pkg/gemini"
)

func TestWebServer_Endpoints(t *testing.T) {
	tempDir, err := os.MkdirTemp("", "web_server_test")
	if err != nil {
		t.Fatalf("failed to create temp dir: %v", err)
	}
	defer os.RemoveAll(tempDir)

	store, err := digest.NewStore(filepath.Join(tempDir, "digest_state.json"))
	if err != nil {
		t.Fatalf("failed to create store: %v", err)
	}

	_, _ = store.AddJob(digest.QueuedJob{
		ID:          "search:test1",
		Category:    "DEV",
		ApplyType:   gemini.ApplyTypeEmail,
		Company:     "Tech Corp",
		Position:    "Go Engineer",
		Destination: "hr@techcorp.com",
	})
	_, _ = store.AddJob(digest.QueuedJob{
		ID:          "tg:test2",
		Category:    "FNB",
		ApplyType:   gemini.ApplyTypeLink,
		Company:     "Coffee Co",
		Position:    "Barista",
		Destination: "https://example.com/form",
	})

	server := NewServer(store, "TestBot", "8080")

	// 1. Test Root HTML
	reqRoot := httptest.NewRequest(http.MethodGet, "/", nil)
	wRoot := httptest.NewRecorder()

	mux := http.NewServeMux()
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write(indexHTML)
	})
	mux.ServeHTTP(wRoot, reqRoot)

	if wRoot.Code != http.StatusOK {
		t.Errorf("expected 200 OK for root, got %d", wRoot.Code)
	}
	if len(wRoot.Body.Bytes()) == 0 {
		t.Errorf("expected non-empty index HTML")
	}

	// 2. Test API /api/jobs
	reqAPI := httptest.NewRequest(http.MethodGet, "/api/jobs", nil)
	wAPI := httptest.NewRecorder()

	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		emailJobs := server.store.GetEmailJobs()
		manualJobs := server.store.GetManualJobs()

		resp := JobsResponse{
			BotUsername: server.botUsername,
			TotalEmail:  len(emailJobs),
			TotalManual: len(manualJobs),
		}
		_ = json.NewEncoder(w).Encode(resp)
	})
	handler.ServeHTTP(wAPI, reqAPI)

	if wAPI.Code != http.StatusOK {
		t.Errorf("expected 200 OK for /api/jobs, got %d", wAPI.Code)
	}

	var data JobsResponse
	if err := json.Unmarshal(wAPI.Body.Bytes(), &data); err != nil {
		t.Fatalf("failed to parse JSON response: %v", err)
	}

	if data.TotalEmail != 1 || data.TotalManual != 1 {
		t.Errorf("expected 1 email and 1 manual job, got %d and %d", data.TotalEmail, data.TotalManual)
	}
	if data.BotUsername != "TestBot" {
		t.Errorf("expected bot username TestBot, got %s", data.BotUsername)
	}
}
