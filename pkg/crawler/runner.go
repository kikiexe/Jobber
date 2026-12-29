package crawler

import (
	"context"
	"errors"
	"fmt"
	"log"
	"os"
	"strings"
	"sync"
	"time"

	"jobber/pkg/config"
	"jobber/pkg/digest"
	"jobber/pkg/gemini"
	"jobber/pkg/history"
	"jobber/pkg/httputil"
	"jobber/pkg/mailer"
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

// JobAnalyzer abstracts the AI operations required by Runner for post analysis and cover letter drafting.
type JobAnalyzer interface {
	AnalyzeDiscoveredPost(ctx context.Context, captionText string, sourceURL string, imageBytes []byte, mimeType string) (*gemini.DiscoveredJob, error)
	GenerateApplicationDraft(ctx context.Context, category, company, position, subjectHint, notes, rawText, cvDevSummary, cvFnBSummary string) (*gemini.ApplicationDraft, error)
}

type cvSummaryCache struct {
	loaded bool
	dev    string
	fnb    string
}

type Runner struct {
	cfg             *config.Config
	sources         []Source
	atsSource       *DirectATSSource
	client          *httputil.Client
	geminiSvc       JobAnalyzer
	mailSvc         mailer.Mailer
	emailVerifier   func(ctx context.Context, rawEmail string) (string, error)
	store           *digest.Store
	historyPath     string
	geminiCallDelay time.Duration
	sourceDelay     time.Duration
	runMu           sync.Mutex
}

// NewRunner creates a new Crawler Runner orchestrator.
// Orders dedicated IT sources (@LokerDeveloper & Search/Instagram/LinkedIn) ahead of general job channels.
func NewRunner(cfg *config.Config, client *httputil.Client, geminiSvc JobAnalyzer, mailSvc mailer.Mailer, store *digest.Store, historyPath string) *Runner {
	var sources []Source
	var generalChannels []Source

	for _, ch := range cfg.TelegramJobChannels {
		trimmed := strings.TrimSpace(ch)
		if trimmed == "" {
			continue
		}
		src := NewTelegramWebSource(trimmed, client)
		if strings.EqualFold(strings.TrimPrefix(trimmed, "@"), "LokerDeveloper") {
			sources = append(sources, src)
		} else {
			generalChannels = append(generalChannels, src)
		}
	}

	if len(cfg.SearchQueries) > 0 {
		sources = append(sources, NewSearchEngineSource(cfg.SearchQueries, cfg.SerperAPIKey, client))
	}

	sources = append(sources, generalChannels...)

	return &Runner{
		cfg:             cfg,
		sources:         sources,
		atsSource:       NewDirectATSSource(DefaultIndonesiaBoards, cfg.BlacklistedCompanies, client),
		client:          client,
		geminiSvc:       geminiSvc,
		mailSvc:         mailSvc,
		emailVerifier:   mailer.VerifyEmail,
		store:           store,
		historyPath:     historyPath,
		geminiCallDelay: defaultGeminiCallDelay,
		sourceDelay:     defaultSourceDelay,
	}
}

func (r *Runner) verifyEmail(ctx context.Context, rawEmail string) (string, error) {
	if r.emailVerifier != nil {
		return r.emailVerifier(ctx, rawEmail)
	}
	cleaned, ok := mailer.SanitizeEmail(rawEmail)
	if !ok || mailer.IsPlaceholderEmail(cleaned) {
		return "", fmt.Errorf("%w: %q", mailer.ErrInvalidEmailSyntax, rawEmail)
	}
	return cleaned, nil
}

type AutoAppliedJob struct {
	Company  string
	Position string
	Email    string
	Subject  string
}

type AutoApplyFailure struct {
	Company  string
	Position string
	Email    string
	Reason   string
}

type AutoApplyBatchResult struct {
	TotalQueued      int
	Sent             []AutoAppliedJob
	SkippedDuplicate int
	Failed           []AutoApplyFailure
}

type ScanSummary struct {
	TotalFetched    int
	InspectedPosts  int
	NewJobsAdded    int
	AutoApplied     int
	AutoApplyFailed int
	AutoAppliedJobs []AutoAppliedJob
	SkippedSeen     int
	Errors          int
}

// Run executes a discovery cycle across all configured sources.
func (r *Runner) Run(ctx context.Context) (*ScanSummary, error) {
	if !r.runMu.TryLock() {
		return nil, ErrScanInProgress
	}
	defer r.runMu.Unlock()

	summary := &ScanSummary{}

	histEntries, _ := history.LoadHistory(r.historyPath)
	cvCache := &cvSummaryCache{}

	// Phase 0: Zero-AI Direct ATS Scan (Greenhouse, Ashby, Workable)
	if r.atsSource != nil {
		log.Println("Starting zero-AI Direct ATS scan across Indonesian boards...")
		atsJobs, atsFetched, atsErrs := r.atsSource.FetchAdmittedJobs(ctx)
		summary.TotalFetched += atsFetched
		summary.Errors += atsErrs
		atsAdded := 0
		for _, job := range atsJobs {
			if r.store.HasSeen(job.ID) {
				summary.SkippedSeen++
				continue
			}
			_ = r.store.MarkSeen(job.ID)
			added, err := r.store.AddJob(job)
			if err != nil {
				log.Printf("Error adding ATS job to store: %v", err)
			} else if added {
				summary.NewJobsAdded++
				atsAdded++
			}
		}
		log.Printf("Direct ATS scan finished: fetched=%d admitted=%d new_added=%d errors=%d", atsFetched, len(atsJobs), atsAdded, atsErrs)
	}

	// Phase 1: Fetch from all configured sources
	var batches [][]RawPost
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
		if len(posts) > 0 {
			batches = append(batches, posts)
		}

		// Polite context-aware delay between sources
		if err := sleepWithContext(ctx, r.sourceDelay); err != nil {
			return summary, err
		}
	}

	// Phase 2: Round-robin interleave posts across sources so no single source starves others
	interleaved := interleaveBatches(batches)

	for _, post := range interleaved {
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

		// 2. Local pre-filter & blacklist check
		if MatchesBlacklist(r.cfg.BlacklistedCompanies, post.Text, post.SourceURL) || !ShouldInspectPost(post) {
			_ = r.store.MarkSeen(post.ID)
			continue
		}

		// 3. Check AI quota limit per scan before network enrichment
		if summary.InspectedPosts >= r.cfg.MaxPostsPerScan {
			log.Printf("Reached MaxPostsPerScan limit (%d), pausing further inspections for this cycle", r.cfg.MaxPostsPerScan)
			return summary, nil
		}

		// 4. Enrich Instagram posts via public captioned embed (populates full caption + flyer ImageURL)
		EnrichPostIfNeeded(ctx, r.client, &post)
		if MatchesBlacklist(r.cfg.BlacklistedCompanies, post.Text, post.SourceURL) || !ShouldInspectPost(post) {
			_ = r.store.MarkSeen(post.ID)
			continue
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
		if err := sleepWithContext(ctx, r.geminiCallDelay); err != nil {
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

		// Deterministic post-AI admission gate (blocks AI false positives for role, seniority, non-ASEAN, blacklist)
		if admitted, reason := ShouldAdmitDiscoveredJob(discovered, r.cfg.BlacklistedCompanies); !admitted {
			if reason != "irrelevant" {
				log.Printf("Admission gate rejected post %s (%s - %s): %s", post.ID, discovered.Company, discovered.Position, reason)
			}
			continue
		}

		// Check duplicate with history.json and auto-apply when job accepts email
		if discovered.ApplyType == gemini.ApplyTypeEmail {
			targetEmail, ok := sanitizeEmailAddress(discovered.Destination)
			if !ok || isPlaceholderEmail(targetEmail) || isTruncatedEmailInText(targetEmail, post.Text) {
				log.Printf("Skipping invalid/truncated email destination %q for post %s", discovered.Destination, post.ID)
				continue
			}
			if len(imageBytes) == 0 && !isEmailPresentInText(targetEmail, post.Text) {
				log.Printf("Skipping hallucinated email %q not present in text-only post %s", targetEmail, post.ID)
				continue
			}

			verifiedEmail, verifyErr := r.verifyEmail(ctx, targetEmail)
			if verifyErr != nil {
				if mailer.IsPermanentEmailError(verifyErr) {
					log.Printf("Skipping non-existent/undeliverable email %q for post %s: %v", targetEmail, post.ID, verifyErr)
					continue
				}
				log.Printf("Temporary DNS verification error for %q (post %s): %v; queuing without auto-apply", targetEmail, post.ID, verifyErr)
			} else {
				targetEmail = verifiedEmail
			}
			discovered.Destination = targetEmail

			_, hasDupContact := history.CheckDuplicate(histEntries, "", targetEmail, discovered.Position)
			if hasDupContact || history.HasRecentEmail(histEntries, targetEmail, history.RecentEmailCooldown) {
				continue
			}

			if verifyErr == nil && r.cfg.AutoApplyEmail && r.mailSvc != nil {
				applied, err := r.tryAutoApplyEmail(ctx, post, discovered, imgHash, cvCache)
				if err == nil {
					summary.AutoApplied++
					summary.AutoAppliedJobs = append(summary.AutoAppliedJobs, applied)
					histEntries = append(histEntries, history.Entry{
						ImageHash: imgHash,
						Company:   discovered.Company,
						Position:  discovered.Position,
						Email:     applied.Email,
						AppliedAt: time.Now(),
					})
					log.Printf("Auto-applied via email: %s at %s -> %s", applied.Position, applied.Company, applied.Email)
					continue
				}
				if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
					return summary, err
				}
				log.Printf("Auto-apply failed for %s (%s) to %s, falling back to digest queue: %v", discovered.Position, discovered.Company, targetEmail, err)
				summary.AutoApplyFailed++
				summary.Errors++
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

	return summary, nil
}

// AutoApplyQueuedEmailJobs sends applications for all currently queued EMAIL jobs in the digest store.
func (r *Runner) AutoApplyQueuedEmailJobs(ctx context.Context) (*AutoApplyBatchResult, error) {
	if r.mailSvc == nil {
		return nil, errors.New("layanan SMTP mailer belum diinisialisasi")
	}
	if !r.runMu.TryLock() {
		return nil, ErrScanInProgress
	}
	defer r.runMu.Unlock()

	emailJobs := r.store.GetEmailJobs()
	result := &AutoApplyBatchResult{
		TotalQueued: len(emailJobs),
	}
	if len(emailJobs) == 0 {
		return result, nil
	}

	histEntries, _ := history.LoadHistory(r.historyPath)
	cvCache := &cvSummaryCache{}

	for _, job := range emailJobs {
		select {
		case <-ctx.Done():
			return result, ctx.Err()
		default:
		}

		targetEmail, verifyErr := r.verifyEmail(ctx, job.Destination)
		if verifyErr != nil {
			if mailer.IsPermanentEmailError(verifyErr) {
				_ = r.store.RemoveJobByID(job.ID)
				log.Printf("ApplyAll removed invalid/non-existent email job %s (%s) -> %s: %v", job.Position, job.Company, job.Destination, verifyErr)
			} else {
				log.Printf("ApplyAll deferred job %s (%s) -> %s due to temporary DNS error: %v", job.Position, job.Company, job.Destination, verifyErr)
			}
			result.Failed = append(result.Failed, AutoApplyFailure{
				Company:  job.Company,
				Position: job.Position,
				Email:    job.Destination,
				Reason:   verifyErr.Error(),
			})
			continue
		}

		_, hasDupContact := history.CheckDuplicate(histEntries, "", targetEmail, job.Position)
		if hasDupContact || history.HasRecentEmail(histEntries, targetEmail, history.RecentEmailCooldown) {
			_ = r.store.RemoveJobByID(job.ID)
			result.SkippedDuplicate++
			continue
		}

		post := RawPost{
			ID:         job.ID,
			SourceName: job.SourceName,
			SourceURL:  job.SourceURL,
			Text:       job.RawText,
		}
		discovered := &gemini.DiscoveredJob{
			IsJobAd:     true,
			IsRelevant:  true,
			Category:    job.Category,
			ApplyType:   job.ApplyType,
			Company:     job.Company,
			Position:    job.Position,
			Destination: targetEmail,
			SubjectHint: job.SubjectHint,
			Notes:       job.Notes,
		}

		applied, err := r.tryAutoApplyEmail(ctx, post, discovered, "", cvCache)
		if err != nil {
			if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
				return result, err
			}
			log.Printf("ApplyAll failed for %s (%s) to %s: %v", job.Position, job.Company, targetEmail, err)
			result.Failed = append(result.Failed, AutoApplyFailure{
				Company:  job.Company,
				Position: job.Position,
				Email:    targetEmail,
				Reason:   err.Error(),
			})
			continue
		}

		_ = r.store.RemoveJobByID(job.ID)
		histEntries = append(histEntries, history.Entry{
			Company:   applied.Company,
			Position:  applied.Position,
			Email:     applied.Email,
			AppliedAt: time.Now(),
		})
		result.Sent = append(result.Sent, applied)
		log.Printf("ApplyAll sent email: %s at %s -> %s", applied.Position, applied.Company, applied.Email)
	}

	return result, nil
}

func (r *Runner) loadCVSummaries(cache *cvSummaryCache) (string, string, error) {
	if cache.loaded {
		return cache.dev, cache.fnb, nil
	}

	devBytes, err := os.ReadFile(r.cfg.DevCVSummaryPath)
	if err != nil {
		return "", "", fmt.Errorf("read dev CV summary: %w", err)
	}
	fnbBytes, err := os.ReadFile(r.cfg.FnBCVSummaryPath)
	if err != nil {
		return "", "", fmt.Errorf("read fnb CV summary: %w", err)
	}

	cache.dev = string(devBytes)
	cache.fnb = string(fnbBytes)
	cache.loaded = true
	return cache.dev, cache.fnb, nil
}

func (r *Runner) tryAutoApplyEmail(ctx context.Context, post RawPost, discovered *gemini.DiscoveredJob, imgHash string, cvCache *cvSummaryCache) (AutoAppliedJob, error) {
	recipient, err := r.verifyEmail(ctx, discovered.Destination)
	if err != nil {
		return AutoAppliedJob{}, err
	}

	devSummary, fnbSummary, err := r.loadCVSummaries(cvCache)
	if err != nil {
		return AutoAppliedJob{}, err
	}

	if err := sleepWithContext(ctx, r.geminiCallDelay); err != nil {
		return AutoAppliedJob{}, err
	}

	draft, err := r.geminiSvc.GenerateApplicationDraft(
		ctx,
		discovered.Category,
		discovered.Company,
		discovered.Position,
		discovered.SubjectHint,
		discovered.Notes,
		post.Text,
		devSummary,
		fnbSummary,
	)
	if err != nil {
		return AutoAppliedJob{}, fmt.Errorf("generate draft: %w", err)
	}

	subject := strings.TrimSpace(draft.Subject)
	body := strings.TrimSpace(draft.EmailDraft)
	if subject == "" || body == "" {
		return AutoAppliedJob{}, errors.New("generated email draft has empty subject or body")
	}

	_, _, attachments := r.cfg.ResolveCVAssets(discovered.Category)
	if err := r.mailSvc.SendEmail(recipient, subject, body, attachments...); err != nil {
		return AutoAppliedJob{}, fmt.Errorf("send email: %w", err)
	}

	if err := history.AddEntry(r.historyPath, discovered.Company, discovered.Position, recipient, imgHash); err != nil {
		log.Printf("Warning: auto-apply email sent to %s but failed to write history: %v", recipient, err)
	}

	return AutoAppliedJob{
		Company:  discovered.Company,
		Position: discovered.Position,
		Email:    recipient,
		Subject:  subject,
	}, nil
}

func interleaveBatches(batches [][]RawPost) []RawPost {
	total := 0
	maxLen := 0
	for _, b := range batches {
		total += len(b)
		if len(b) > maxLen {
			maxLen = len(b)
		}
	}
	result := make([]RawPost, 0, total)
	for i := 0; i < maxLen; i++ {
		for _, b := range batches {
			if i < len(b) {
				result = append(result, b[i])
			}
		}
	}
	return result
}
