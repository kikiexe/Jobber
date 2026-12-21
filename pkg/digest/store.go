package digest

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"jobber/pkg/gemini"
)

const (
	SeenPostTTL   = 21 * 24 * time.Hour // 21 days retention (> PendingJobTTL to prevent re-crawling)
	PendingJobTTL = 14 * 24 * time.Hour // 14 days (2 weeks) retention for pending jobs
)

type QueuedJob struct {
	ID           string           `json:"id"`
	Category     string           `json:"category"`
	ApplyType    gemini.ApplyType `json:"apply_type"`
	Company      string           `json:"company"`
	Position     string           `json:"position"`
	Destination  string           `json:"destination"`
	SubjectHint  string           `json:"subject_hint"`
	Notes        string           `json:"notes"`
	SourceName   string           `json:"source_name"`
	SourceURL    string           `json:"source_url"`
	RawText      string           `json:"raw_text"`
	DiscoveredAt time.Time        `json:"discovered_at"`
}

type StoreData struct {
	OwnerChatID   int64                `json:"owner_chat_id"`
	SeenPosts     map[string]time.Time `json:"seen_posts"`
	PendingDigest []QueuedJob          `json:"pending_digest"`
}

type Store struct {
	filePath string
	mu       sync.Mutex
	data     StoreData
}

// NewStore initializes or loads an existing store file.
func NewStore(filePath string) (*Store, error) {
	s := &Store{
		filePath: filePath,
		data: StoreData{
			SeenPosts:     make(map[string]time.Time),
			PendingDigest: []QueuedJob{},
		},
	}

	if err := s.load(); err != nil {
		return nil, err
	}

	return s, nil
}

func (s *Store) load() error {
	s.mu.Lock()
	defer s.mu.Unlock()

	if _, err := os.Stat(s.filePath); os.IsNotExist(err) {
		return nil
	}

	raw, err := os.ReadFile(s.filePath)
	if err != nil {
		return fmt.Errorf("failed to read store file %s: %w", s.filePath, err)
	}

	if len(raw) == 0 {
		return nil
	}

	if err := json.Unmarshal(raw, &s.data); err != nil {
		return fmt.Errorf("failed to unmarshal store data: %w", err)
	}

	if s.data.SeenPosts == nil {
		s.data.SeenPosts = make(map[string]time.Time)
	}
	if s.data.PendingDigest == nil {
		s.data.PendingDigest = []QueuedJob{}
	}

	if s.prunePendingLocked(time.Now()) {
		_ = s.saveLocked()
	}

	return nil
}

func (s *Store) prunePendingLocked(now time.Time) bool {
	if len(s.data.PendingDigest) == 0 {
		return false
	}

	kept := make([]QueuedJob, 0, len(s.data.PendingDigest))
	for _, j := range s.data.PendingDigest {
		if now.Sub(j.DiscoveredAt) <= PendingJobTTL {
			kept = append(kept, j)
		}
	}

	if len(kept) == len(s.data.PendingDigest) {
		return false
	}

	s.data.PendingDigest = kept
	return true
}

// Save writes data atomically using a temporary file.
func (s *Store) Save() error {
	s.mu.Lock()
	defer s.mu.Unlock()

	return s.saveLocked()
}

func (s *Store) saveLocked() error {
	// Auto prune seen posts (> 14 days) and stale pending jobs (> 7 days)
	now := time.Now()
	for id, seenAt := range s.data.SeenPosts {
		if now.Sub(seenAt) > SeenPostTTL {
			delete(s.data.SeenPosts, id)
		}
	}
	s.prunePendingLocked(now)

	dir := filepath.Dir(s.filePath)
	if dir != "" && dir != "." {
		if err := os.MkdirAll(dir, 0755); err != nil {
			return fmt.Errorf("failed to create dir for store: %w", err)
		}
	}

	tmpFile := fmt.Sprintf("%s.tmp", s.filePath)
	raw, err := json.MarshalIndent(s.data, "", "  ")
	if err != nil {
		return fmt.Errorf("failed to marshal store data: %w", err)
	}

	if err := os.WriteFile(tmpFile, raw, 0600); err != nil {
		return fmt.Errorf("failed to write tmp store file: %w", err)
	}

	if err := os.Rename(tmpFile, s.filePath); err != nil {
		return fmt.Errorf("failed to rename store file: %w", err)
	}

	return nil
}

func (s *Store) GetOwnerChatID() int64 {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.data.OwnerChatID
}

func (s *Store) SetOwnerChatID(chatID int64) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	if s.data.OwnerChatID != chatID {
		s.data.OwnerChatID = chatID
		return s.saveLocked()
	}
	return nil
}

func (s *Store) HasSeen(postID string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()

	_, exists := s.data.SeenPosts[postID]
	return exists
}

func (s *Store) MarkSeen(postID string) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	s.data.SeenPosts[postID] = time.Now()
	return s.saveLocked()
}

func normalizeDedupKey(s string) string {
	replaced := strings.ReplaceAll(strings.ToLower(strings.TrimSpace(s)), "-", " ")
	return strings.Join(strings.Fields(replaced), " ")
}

func (s *Store) AddJob(job QueuedJob) (bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	cleanDest := strings.ToLower(strings.TrimSpace(job.Destination))
	cleanPos := normalizeDedupKey(job.Position)
	cleanComp := normalizeDedupKey(job.Company)

	if job.DiscoveredAt.IsZero() {
		job.DiscoveredAt = time.Now()
	}

	// Deduplication: check both (Destination, Position) and cross-source (Company, Position)
	for i, pj := range s.data.PendingDigest {
		existingDest := strings.ToLower(strings.TrimSpace(pj.Destination))
		existingPos := normalizeDedupKey(pj.Position)
		existingComp := normalizeDedupKey(pj.Company)

		if cleanDest != "" && existingDest == cleanDest && existingPos == cleanPos {
			return false, nil
		}

		if cleanComp != "" && cleanComp != "unknown" && existingComp == cleanComp && existingPos == cleanPos {
			// Upgrade LINK entry to EMAIL if a direct email channel is discovered for the same role
			if pj.ApplyType == gemini.ApplyTypeLink && job.ApplyType == gemini.ApplyTypeEmail {
				if len(pj.Notes) > len(job.Notes) {
					job.Notes = pj.Notes
				}
				if job.RawText == "" && pj.RawText != "" {
					job.RawText = pj.RawText
				}
				s.data.PendingDigest[i] = job
				if err := s.saveLocked(); err != nil {
					return false, err
				}
				return true, nil
			}
			// Enrich existing entry if a follow-up carousel slide provides fuller Notes or RawText
			updated := false
			if len(job.Notes) > len(pj.Notes) {
				s.data.PendingDigest[i].Notes = job.Notes
				updated = true
			}
			if pj.RawText == "" && job.RawText != "" {
				s.data.PendingDigest[i].RawText = job.RawText
				updated = true
			}
			if updated {
				_ = s.saveLocked()
			}
			return false, nil
		}
	}

	s.data.PendingDigest = append(s.data.PendingDigest, job)
	if err := s.saveLocked(); err != nil {
		return false, err
	}

	return true, nil
}

func (s *Store) GetEmailJobs() []QueuedJob {
	s.mu.Lock()
	defer s.mu.Unlock()

	if s.prunePendingLocked(time.Now()) {
		_ = s.saveLocked()
	}

	var result []QueuedJob
	for _, j := range s.data.PendingDigest {
		if j.ApplyType == gemini.ApplyTypeEmail {
			result = append(result, j)
		}
	}
	return result
}

func (s *Store) GetManualJobs() []QueuedJob {
	s.mu.Lock()
	defer s.mu.Unlock()

	if s.prunePendingLocked(time.Now()) {
		_ = s.saveLocked()
	}

	var result []QueuedJob
	for _, j := range s.data.PendingDigest {
		if j.ApplyType == gemini.ApplyTypeLink {
			result = append(result, j)
		}
	}
	return result
}

func (s *Store) GetAllPendingJobs() []QueuedJob {
	s.mu.Lock()
	defer s.mu.Unlock()

	if s.prunePendingLocked(time.Now()) {
		_ = s.saveLocked()
	}

	result := make([]QueuedJob, len(s.data.PendingDigest))
	copy(result, s.data.PendingDigest)
	return result
}

// NormalizeJobID converts a job ID with special characters into a safe identifier for Telegram commands.
func NormalizeJobID(id string) string {
	r := strings.NewReplacer(":", "_", "/", "_", "-", "_", "@", "_")
	return r.Replace(id)
}

// GetJobByID retrieves a queued job by exact ID, normalized ID, or short hash match.
func (s *Store) GetJobByID(target string) (QueuedJob, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()

	if s.prunePendingLocked(time.Now()) {
		_ = s.saveLocked()
	}

	cleaned := strings.TrimSpace(target)
	if cleaned == "" {
		return QueuedJob{}, false
	}

	normalizedTarget := strings.ToLower(NormalizeJobID(cleaned))

	for _, j := range s.data.PendingDigest {
		if j.ID == cleaned {
			return j, true
		}
		if strings.ToLower(NormalizeJobID(j.ID)) == normalizedTarget {
			return j, true
		}
		// Match short hash suffix or substring (e.g. "bc5630e6" from "search:bc5630e65e5858e7")
		if len(normalizedTarget) >= 6 && strings.Contains(strings.ToLower(NormalizeJobID(j.ID)), normalizedTarget) {
			return j, true
		}
	}

	return QueuedJob{}, false
}

func (s *Store) RemoveJobByID(jobID string) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	var filtered []QueuedJob
	for _, j := range s.data.PendingDigest {
		if j.ID != jobID {
			filtered = append(filtered, j)
		}
	}

	s.data.PendingDigest = filtered
	return s.saveLocked()
}

func (s *Store) ClearPendingJobs() error {
	s.mu.Lock()
	defer s.mu.Unlock()

	s.data.PendingDigest = []QueuedJob{}
	return s.saveLocked()
}

// PrunePending removes queued jobs for which keep returns false and persists the store if any were dropped.
func (s *Store) PrunePending(keep func(QueuedJob) bool) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	kept := make([]QueuedJob, 0, len(s.data.PendingDigest))
	removed := 0
	for _, j := range s.data.PendingDigest {
		if keep(j) {
			kept = append(kept, j)
		} else {
			removed++
		}
	}

	if removed == 0 {
		return 0, nil
	}

	s.data.PendingDigest = kept
	if err := s.saveLocked(); err != nil {
		return removed, err
	}
	return removed, nil
}
