package digest

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"jobber/pkg/gemini"
)

func TestStore_AddAndRetrieve(t *testing.T) {
	tempDir, err := os.MkdirTemp("", "jobber_digest_test")
	if err != nil {
		t.Fatalf("failed to create temp dir: %v", err)
	}
	defer os.RemoveAll(tempDir)

	filePath := filepath.Join(tempDir, "digest_state.json")
	store, err := NewStore(filePath)
	if err != nil {
		t.Fatalf("failed to create store: %v", err)
	}

	jobEmail := QueuedJob{
		ID:          "tg:101",
		Category:    "DEV",
		ApplyType:   gemini.ApplyTypeEmail,
		Company:     "Company A",
		Position:    "Go Developer",
		Destination: "hr@companya.com",
		Notes:       "Remote",
	}

	jobManual := QueuedJob{
		ID:          "tg:102",
		Category:    "FNB",
		ApplyType:   gemini.ApplyTypeLink,
		Company:     "Cafe B",
		Position:    "Barista",
		Destination: "https://forms.gle/cafeb",
		Notes:       "Bandung",
	}

	added, err := store.AddJob(jobEmail)
	if err != nil || !added {
		t.Fatalf("expected jobEmail added, got added=%v, err=%v", added, err)
	}

	addedManual, err := store.AddJob(jobManual)
	if err != nil || !addedManual {
		t.Fatalf("expected jobManual added, got added=%v, err=%v", addedManual, err)
	}

	// Test deduplication
	addedDup, err := store.AddJob(jobEmail)
	if err != nil || addedDup {
		t.Fatalf("expected duplicate not added, got added=%v, err=%v", addedDup, err)
	}

	emails := store.GetEmailJobs()
	if len(emails) != 1 || emails[0].Company != "Company A" {
		t.Errorf("expected 1 email job for Company A, got %v", emails)
	}

	manuals := store.GetManualJobs()
	if len(manuals) != 1 || manuals[0].Company != "Cafe B" {
		t.Errorf("expected 1 manual job for Cafe B, got %v", manuals)
	}

	// Test RemoveJobByID
	if err := store.RemoveJobByID("tg:101"); err != nil {
		t.Fatalf("failed to remove job: %v", err)
	}
	if len(store.GetEmailJobs()) != 0 {
		t.Errorf("expected 0 email jobs after removal")
	}

	// Test ClearPendingJobs
	if err := store.ClearPendingJobs(); err != nil {
		t.Fatalf("failed to clear pending jobs: %v", err)
	}
	if len(store.GetAllPendingJobs()) != 0 {
		t.Errorf("expected 0 pending jobs after clear")
	}

	// Test cross-source (Company, Position) deduplication and LINK -> EMAIL upgrade
	linkRole := QueuedJob{
		ID:          "rss:201",
		Category:    "DEV",
		ApplyType:   gemini.ApplyTypeLink,
		Company:     "Datasaur",
		Position:    "Full-Stack Engineer",
		Destination: "https://portal.example.com/datasaur",
	}
	emailRole := QueuedJob{
		ID:          "tg:202",
		Category:    "DEV",
		ApplyType:   gemini.ApplyTypeEmail,
		Company:     "Datasaur",
		Position:    "Full Stack Engineer",
		Destination: "careers@datasaur.ai",
	}

	if added, err := store.AddJob(linkRole); err != nil || !added {
		t.Fatalf("expected linkRole added, got added=%v err=%v", added, err)
	}
	if upgraded, err := store.AddJob(emailRole); err != nil || !upgraded {
		t.Fatalf("expected emailRole to upgrade linkRole, got upgraded=%v err=%v", upgraded, err)
	}
	if dupLink, err := store.AddJob(linkRole); err != nil || dupLink {
		t.Fatalf("expected subsequent linkRole duplicate skipped, got added=%v err=%v", dupLink, err)
	}

	if len(store.GetEmailJobs()) != 1 || len(store.GetManualJobs()) != 0 {
		t.Errorf("expected 1 upgraded EMAIL job and 0 LINK jobs, got email=%d manual=%d", len(store.GetEmailJobs()), len(store.GetManualJobs()))
	}
}

func TestStore_SeenPosts_AutoPrune(t *testing.T) {
	tempDir, err := os.MkdirTemp("", "jobber_digest_test")
	if err != nil {
		t.Fatalf("failed to create temp dir: %v", err)
	}
	defer os.RemoveAll(tempDir)

	filePath := filepath.Join(tempDir, "digest_state.json")
	store, err := NewStore(filePath)
	if err != nil {
		t.Fatalf("failed to create store: %v", err)
	}

	// Manually inject an old seen post (> SeenPostTTL) and a fresh one
	oldTime := time.Now().Add(-(SeenPostTTL + 24*time.Hour))
	freshTime := time.Now().Add(-1 * time.Hour)

	store.mu.Lock()
	store.data.SeenPosts["old_post"] = oldTime
	store.data.SeenPosts["fresh_post"] = freshTime
	store.mu.Unlock()

	if err := store.Save(); err != nil {
		t.Fatalf("failed to save store: %v", err)
	}

	// Reload store and check if old_post was pruned
	reloadedStore, err := NewStore(filePath)
	if err != nil {
		t.Fatalf("failed to reload store: %v", err)
	}

	if reloadedStore.HasSeen("old_post") {
		t.Errorf("expected old_post to be pruned after 14 days TTL")
	}
	if !reloadedStore.HasSeen("fresh_post") {
		t.Errorf("expected fresh_post to be retained")
	}
}

func TestStore_PendingJobs_AutoPrune(t *testing.T) {
	tempDir, err := os.MkdirTemp("", "jobber_digest_prune_test")
	if err != nil {
		t.Fatalf("failed to create temp dir: %v", err)
	}
	defer os.RemoveAll(tempDir)

	filePath := filepath.Join(tempDir, "digest_state.json")
	store, err := NewStore(filePath)
	if err != nil {
		t.Fatalf("failed to create store: %v", err)
	}

	staleJob := QueuedJob{
		ID:           "tg:stale",
		Category:     "DEV",
		ApplyType:    gemini.ApplyTypeEmail,
		Company:      "Old Corp",
		Position:     "Backend Developer",
		Destination:  "hr@oldcorp.id",
		DiscoveredAt: time.Now().Add(-(PendingJobTTL + 24*time.Hour)),
	}
	freshJob := QueuedJob{
		ID:           "tg:fresh",
		Category:     "DEV",
		ApplyType:    gemini.ApplyTypeEmail,
		Company:      "Fresh Corp",
		Position:     "Fullstack Developer",
		Destination:  "hr@freshcorp.id",
		DiscoveredAt: time.Now().Add(-2 * time.Hour),
	}

	// Bypass AddJob save prune by writing raw state and reloading
	store.mu.Lock()
	store.data.PendingDigest = []QueuedJob{staleJob, freshJob}
	store.mu.Unlock()

	// GetEmailJobs must auto-prune stale job on read
	emails := store.GetEmailJobs()
	if len(emails) != 1 || emails[0].ID != "tg:fresh" {
		t.Fatalf("expected only fresh job after auto-prune, got %+v", emails)
	}

	// Reload from disk and verify stale job stayed pruned
	reloaded, err := NewStore(filePath)
	if err != nil {
		t.Fatalf("failed to reload store: %v", err)
	}
	if jobs := reloaded.GetAllPendingJobs(); len(jobs) != 1 || jobs[0].ID != "tg:fresh" {
		t.Fatalf("expected 1 fresh job persisted after reload, got %+v", jobs)
	}
}

func TestStore_OwnerChatID(t *testing.T) {
	tempDir, err := os.MkdirTemp("", "jobber_digest_test")
	if err != nil {
		t.Fatalf("failed to create temp dir: %v", err)
	}
	defer os.RemoveAll(tempDir)

	filePath := filepath.Join(tempDir, "digest_state.json")
	store, err := NewStore(filePath)
	if err != nil {
		t.Fatalf("failed to create store: %v", err)
	}

	if store.GetOwnerChatID() != 0 {
		t.Errorf("expected initial 0, got %d", store.GetOwnerChatID())
	}

	if err := store.SetOwnerChatID(987654321); err != nil {
		t.Fatalf("failed to set owner chat id: %v", err)
	}

	if store.GetOwnerChatID() != 987654321 {
		t.Errorf("expected 987654321, got %d", store.GetOwnerChatID())
	}
}

func TestStore_GetJobByID(t *testing.T) {
	tempDir, err := os.MkdirTemp("", "jobber_digest_test")
	if err != nil {
		t.Fatalf("failed to create temp dir: %v", err)
	}
	defer os.RemoveAll(tempDir)

	filePath := filepath.Join(tempDir, "digest_state.json")
	store, err := NewStore(filePath)
	if err != nil {
		t.Fatalf("failed to create store: %v", err)
	}

	job := QueuedJob{
		ID:          "search:bc5630e65e5858e7",
		Category:    "DEV",
		ApplyType:   gemini.ApplyTypeEmail,
		Company:     "Find Your Tutor",
		Position:    "Fullstack Developer",
		Destination: "contact@findyourtutor.co.uk",
	}

	_, _ = store.AddJob(job)

	// Test exact ID match
	found, ok := store.GetJobByID("search:bc5630e65e5858e7")
	if !ok || found.Company != "Find Your Tutor" {
		t.Errorf("expected exact match, got %v (ok=%v)", found, ok)
	}

	// Test normalized ID match (replace : and / with _)
	found, ok = store.GetJobByID("search_bc5630e65e5858e7")
	if !ok || found.Company != "Find Your Tutor" {
		t.Errorf("expected normalized match, got %v (ok=%v)", found, ok)
	}

	// Test short hash match
	found, ok = store.GetJobByID("bc5630e6")
	if !ok || found.Company != "Find Your Tutor" {
		t.Errorf("expected short hash match, got %v (ok=%v)", found, ok)
	}

	// Test nonexistent
	_, ok = store.GetJobByID("nonexistent_id")
	if ok {
		t.Errorf("expected false for nonexistent id")
	}
}
