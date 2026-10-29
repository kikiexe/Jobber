package crawler

import (
	"context"
	"errors"
	"log"
	"strings"
	"sync"
	"time"

	"jobber/pkg/config"
	"jobber/pkg/digest"
	"jobber/pkg/gemini"
	"jobber/pkg/history"
	"jobber/pkg/httputil"
)

var ErrScanInProgress = errors.New("proses pemindaian sedang berjalan")

const (
	defaultGeminiCallDelay = 2 * time.Second
	defaultSourceDelay     = 500 * time.Millisecond
)

func sleepWithContext(ctx context.Context, d time.Duration) error {
	if d <= 0 {
		return nil
	}
	timer := time.NewTimer(d)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return nil
	}
}

type Runner struct {
	cfg         *config.Config
	sources     []Source
	client      *httputil.Client
	geminiSvc   *gemini.Service
	store       *digest.Store
	historyPath string
	runMu       sync.Mutex
}

// NewRunner creates a new Crawler Runner orchestrator.
func NewRunner(cfg *config.Config, client *httputil.Client, geminiSvc *gemini.Service, store *digest.Store, historyPath string) *Runner {
	var sources []Source

	// 1. Telegram Web Channels
	for _, ch := range cfg.TelegramJobChannels {
		if strings.TrimSpace(ch) != "" {
			sources = append(sources, NewTelegramWebSource(ch, client))
		}
	}

	// 2. Search Engine Source (Serper JSON or Bing RSS)
	if len(cfg.SearchQueries) > 0 {
		sources = append(sources, NewSearchEngineSource(cfg.SearchQueries, cfg.SerperAPIKey, client))
	}

	return &Runner{
		cfg:         cfg,
		sources:     sources,
		client:      client,
		geminiSvc:   geminiSvc,
		store:       store,
		historyPath: historyPath,
	}
}

type ScanSummary struct {
	TotalFetched   int
	InspectedPosts int
	NewJobsAdded   int
	SkippedSeen    int
	Errors         int
}

// Run executes a discovery cycle across all configured sources.
func (r *Runner) Run(ctx context.Context) (*ScanSummary, error) {
	if !r.runMu.TryLock() {
		return nil, ErrScanInProgress
	}
	defer r.runMu.Unlock()

	summary := &ScanSummary{}

	histEntries, _ := history.LoadHistory(r.historyPath)

	for _, src := range r.sources {
		select {
		case <-ctx.Done():
			return summary, ctx.Err()
		default:
		}

		log.Printf("Starting scan on source: %s", src.Name())
		posts, err := src.Fetch(ctx)
		if err != nil {
			log.Printf("Error fetching from source %s: %v", src.Name(), err)
			summary.Errors++
			continue
		}

		summary.TotalFetched += len(posts)

		for _, post := range posts {
			select {
			case <-ctx.Done():
				return summary, ctx.Err()
			default:
			}

			// 1. Check if post was already seen
			if r.store.HasSeen(post.ID) {
				summary.SkippedSeen++
				continue
			}

			// 2. Local pre-filter check
			if !ShouldInspectPost(post) {
				_ = r.store.MarkSeen(post.ID)
				continue
			}

			// 3. Check AI quota limit per scan
			if summary.InspectedPosts >= r.cfg.MaxPostsPerScan {
				log.Printf("Reached MaxPostsPerScan limit (%d), pausing further inspections for this cycle", r.cfg.MaxPostsPerScan)
				return summary, nil
			}

			// Download image flyer if available and check duplicate image hash
			var imageBytes []byte
			var mimeType string
			var imgHash string

			if post.ImageURL != "" {
				imgData, detectedMIME, err := r.client.GetBytes(ctx, post.ImageURL, httputil.MaxImageBytes)
				if err == nil {
					imageBytes = imgData
					mimeType = detectedMIME
					imgHash = history.ComputeSHA256Bytes(imageBytes)

					// Skip if image hash already exists in history.json
					hasDup, _ := history.CheckDuplicate(histEntries, imgHash, "", "")
					if hasDup {
						_ = r.store.MarkSeen(post.ID)
						continue
					}
				}
			}

			summary.InspectedPosts++

			// Context-aware pacing delay between Gemini Free Tier calls
			if err := sleepWithContext(ctx, defaultGeminiCallDelay); err != nil {
				return summary, err
			}

			discovered, err := r.geminiSvc.AnalyzeDiscoveredPost(ctx, post.Text, post.SourceURL, imageBytes, mimeType)
			if err != nil {
				log.Printf("Gemini analysis error for post %s: %v", post.ID, err)
				summary.Errors++
				continue
			}

			// Mark seen only after Gemini analysis succeeds so transient API errors can be retried
			_ = r.store.MarkSeen(post.ID)

			if discovered == nil || !discovered.IsJobAd || !discovered.IsRelevant || discovered.ApplyType == gemini.ApplyTypeNone {
				continue
			}

			// Check duplicate with history.json
			if discovered.ApplyType == gemini.ApplyTypeEmail {
				_, hasDupContact := history.CheckDuplicate(histEntries, "", discovered.Destination, discovered.Position)
				if hasDupContact {
					continue
				}
			}

			queued := digest.QueuedJob{
				ID:           post.ID,
				Category:     discovered.Category,
				ApplyType:    discovered.ApplyType,
				Company:      discovered.Company,
				Position:     discovered.Position,
				Destination:  discovered.Destination,
				SubjectHint:  discovered.SubjectHint,
				Notes:        discovered.Notes,
				SourceName:   post.SourceName,
				SourceURL:    post.SourceURL,
				RawText:      post.Text,
				DiscoveredAt: time.Now(),
			}

			added, err := r.store.AddJob(queued)
			if err != nil {
				log.Printf("Error adding job to store: %v", err)
			} else if added {
				summary.NewJobsAdded++
			}
		}

		// Polite context-aware delay between sources
		if err := sleepWithContext(ctx, defaultSourceDelay); err != nil {
			return summary, err
		}
	}

	return summary, nil
}
