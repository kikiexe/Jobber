package crawler

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"jobber/pkg/config"
	"jobber/pkg/digest"
	"jobber/pkg/gemini"
	"jobber/pkg/history"
	"jobber/pkg/mailer"
)

type stubSource struct {
	name  string
	posts []RawPost
}

func (s *stubSource) Name() string { return s.name }
func (s *stubSource) Fetch(_ context.Context) ([]RawPost, error) {
	return s.posts, nil
}

type stubAnalyzer struct {
	discoveredByPost map[string]*gemini.DiscoveredJob
	draft            *gemini.ApplicationDraft
	draftErr         error
	draftCalls       int
}

func (a *stubAnalyzer) AnalyzeDiscoveredPost(_ context.Context, captionText string, _ string, _ []byte, _ string) (*gemini.DiscoveredJob, error) {
	if job, ok := a.discoveredByPost[captionText]; ok {
		copied := *job
		return &copied, nil
	}
	return &gemini.DiscoveredJob{IsJobAd: false, IsRelevant: false, ApplyType: gemini.ApplyTypeNone}, nil
}

func (a *stubAnalyzer) GenerateApplicationDraft(_ context.Context, _, _, _, _, _, _, _, _ string) (*gemini.ApplicationDraft, error) {
	a.draftCalls++
	if a.draftErr != nil {
		return nil, a.draftErr
	}
	copied := *a.draft
	return &copied, nil
}

type sentMailRecord struct {
	to          string
	subject     string
	body        string
	attachments []string
}

type stubMailer struct {
	sent []sentMailRecord
	err  error
}

func (m *stubMailer) SendEmail(to string, subject string, body string, attachmentPaths ...string) error {
	if m.err != nil {
		return m.err
	}
	m.sent = append(m.sent, sentMailRecord{
		to:          to,
		subject:     subject,
		body:        body,
		attachments: append([]string(nil), attachmentPaths...),
	})
	return nil
}

func newTestRunnerSetup(t *testing.T, autoApply bool, posts []RawPost, analyzer *stubAnalyzer, mailSvc *stubMailer) (*Runner, *digest.Store, string) {
	t.Helper()

	tmpDir := t.TempDir()
	devSummary := filepath.Join(tmpDir, "cv-dev.md")
	fnbSummary := filepath.Join(tmpDir, "cv-fnb.md")
	if err := os.WriteFile(devSummary, []byte("Fullstack Developer CV Summary"), 0600); err != nil {
		t.Fatalf("write dev summary: %v", err)
	}
	if err := os.WriteFile(fnbSummary, []byte("Barista CV Summary"), 0600); err != nil {
		t.Fatalf("write fnb summary: %v", err)
	}

	storePath := filepath.Join(tmpDir, "digest_state.json")
	store, err := digest.NewStore(storePath)
	if err != nil {
		t.Fatalf("new store: %v", err)
	}

	historyPath := filepath.Join(tmpDir, "history.json")
	cfg := &config.Config{
		DevCVPath:        filepath.Join(tmpDir, "cv-dev.pdf"),
		DevPortfolioPath: filepath.Join(tmpDir, "portfolio.pdf"),
		DevCVSummaryPath: devSummary,
		FnBCVPath:        filepath.Join(tmpDir, "cv-fnb.pdf"),
		FnBCVSummaryPath: fnbSummary,
		MaxPostsPerScan:  10,
		AutoApplyEmail:   autoApply,
	}

	runner := &Runner{
		cfg:             cfg,
		sources:         []Source{&stubSource{name: "stub", posts: posts}},
		atsSource:       nil,
		geminiSvc:       analyzer,
		mailSvc:         mailSvc,
		store:           store,
		historyPath:     historyPath,
		geminiCallDelay: 0,
		sourceDelay:     0,
	}

	return runner, store, historyPath
}

func TestRunnerAutoApplyEmail_SuccessAndInScanDedup(t *testing.T) {
	now := time.Now()
	post1Text := "Hiring Junior Fullstack Developer Laravel React Jakarta kirim CV ke hr@acme.co.id"
	post2Text := "Lowongan Junior Fullstack Developer Laravel React Jakarta email ke hr@acme.co.id"

	posts := []RawPost{
		{ID: "tg:1", SourceName: "stub", Text: post1Text, PublishedAt: now},
		{ID: "tg:2", SourceName: "stub", Text: post2Text, PublishedAt: now},
	}

	analyzer := &stubAnalyzer{
		discoveredByPost: map[string]*gemini.DiscoveredJob{
			post1Text: {
				IsJobAd:     true,
				IsRelevant:  true,
				Category:    "DEV",
				ApplyType:   gemini.ApplyTypeEmail,
				Company:     "PT Acme Tech",
				Position:    "Junior Fullstack Developer",
				Destination: "mailto:hr@acme.co.id.",
				Notes:       "Laravel & React, Jakarta, Fresh Graduate",
			},
			post2Text: {
				IsJobAd:     true,
				IsRelevant:  true,
				Category:    "DEV",
				ApplyType:   gemini.ApplyTypeEmail,
				Company:     "PT Acme Tech",
				Position:    "Junior Fullstack Developer",
				Destination: "hr@acme.co.id",
				Notes:       "Laravel & React, Jakarta, Fresh Graduate",
			},
		},
		draft: &gemini.ApplicationDraft{
			Subject:    "Berkas Lamaran - Putra - Junior Fullstack Developer",
			EmailDraft: "Dengan hormat,\n\nSaya tertarik melamar posisi ini.",
		},
	}

	mailSvc := &stubMailer{}
	runner, store, historyPath := newTestRunnerSetup(t, true, posts, analyzer, mailSvc)

	summary, err := runner.Run(context.Background())
	if err != nil {
		t.Fatalf("runner.Run error: %v", err)
	}

	if summary.AutoApplied != 1 {
		t.Fatalf("expected AutoApplied=1, got %d", summary.AutoApplied)
	}
	if summary.NewJobsAdded != 0 {
		t.Fatalf("expected NewJobsAdded=0, got %d", summary.NewJobsAdded)
	}
	if len(mailSvc.sent) != 1 {
		t.Fatalf("expected exactly 1 sent email (in-scan dedup), got %d", len(mailSvc.sent))
	}
	if mailSvc.sent[0].to != "hr@acme.co.id" {
		t.Errorf("expected sanitized email hr@acme.co.id, got %s", mailSvc.sent[0].to)
	}
	if len(mailSvc.sent[0].attachments) != 2 {
		t.Errorf("expected 2 DEV attachments (CV + Portfolio), got %v", mailSvc.sent[0].attachments)
	}
	if len(store.GetEmailJobs()) != 0 {
		t.Errorf("expected 0 queued email jobs after auto-apply, got %d", len(store.GetEmailJobs()))
	}

	entries, err := history.LoadHistory(historyPath)
	if err != nil {
		t.Fatalf("load history: %v", err)
	}
	if len(entries) != 1 || entries[0].Email != "hr@acme.co.id" {
		t.Errorf("expected 1 history entry for hr@acme.co.id, got %+v", entries)
	}
}

func TestRunnerAutoApplyEmail_FallbackToQueueOnSMTPError(t *testing.T) {
	postText := "Hiring Junior Backend Developer Golang Indonesia kirim CV ke jobs@startup.id"
	posts := []RawPost{
		{ID: "tg:10", SourceName: "stub", Text: postText, PublishedAt: time.Now()},
	}

	analyzer := &stubAnalyzer{
		discoveredByPost: map[string]*gemini.DiscoveredJob{
			postText: {
				IsJobAd:     true,
				IsRelevant:  true,
				Category:    "DEV",
				ApplyType:   gemini.ApplyTypeEmail,
				Company:     "Startup ID",
				Position:    "Junior Backend Developer",
				Destination: "jobs@startup.id",
				Notes:       "Golang, Remote Indonesia",
			},
		},
		draft: &gemini.ApplicationDraft{
			Subject:    "Lamaran Junior Backend Developer",
			EmailDraft: "Dengan hormat,\n\nTerlampir CV saya.",
		},
	}

	mailSvc := &stubMailer{err: errors.New("smtp connection refused")}
	runner, store, historyPath := newTestRunnerSetup(t, true, posts, analyzer, mailSvc)

	summary, err := runner.Run(context.Background())
	if err != nil {
		t.Fatalf("runner.Run error: %v", err)
	}

	if summary.AutoApplied != 0 || summary.AutoApplyFailed != 1 {
		t.Fatalf("expected AutoApplied=0 AutoApplyFailed=1, got %d / %d", summary.AutoApplied, summary.AutoApplyFailed)
	}
	if summary.NewJobsAdded != 1 || len(store.GetEmailJobs()) != 1 {
		t.Fatalf("expected failed email job to fall back into digest queue, got NewJobsAdded=%d queued=%d", summary.NewJobsAdded, len(store.GetEmailJobs()))
	}

	entries, _ := history.LoadHistory(historyPath)
	if len(entries) != 0 {
		t.Errorf("expected no history entry on failed SMTP send, got %d", len(entries))
	}
}

func TestRunnerAutoApplyEmail_DisabledQueuesJob(t *testing.T) {
	postText := "Hiring Junior Frontend Developer React TypeScript Jakarta kirim CV ke careers@web.id"
	posts := []RawPost{
		{ID: "tg:20", SourceName: "stub", Text: postText, PublishedAt: time.Now()},
	}

	analyzer := &stubAnalyzer{
		discoveredByPost: map[string]*gemini.DiscoveredJob{
			postText: {
				IsJobAd:     true,
				IsRelevant:  true,
				Category:    "DEV",
				ApplyType:   gemini.ApplyTypeEmail,
				Company:     "Web ID",
				Position:    "Junior Frontend Developer",
				Destination: "careers@web.id",
				Notes:       "React TypeScript, Jakarta",
			},
		},
		draft: &gemini.ApplicationDraft{
			Subject:    "Lamaran",
			EmailDraft: "Halo",
		},
	}

	mailSvc := &stubMailer{}
	runner, store, _ := newTestRunnerSetup(t, false, posts, analyzer, mailSvc)

	summary, err := runner.Run(context.Background())
	if err != nil {
		t.Fatalf("runner.Run error: %v", err)
	}

	if summary.AutoApplied != 0 || len(mailSvc.sent) != 0 || analyzer.draftCalls != 0 {
		t.Fatalf("expected no auto-apply when disabled, got auto=%d sent=%d drafts=%d", summary.AutoApplied, len(mailSvc.sent), analyzer.draftCalls)
	}
	if summary.NewJobsAdded != 1 || len(store.GetEmailJobs()) != 1 {
		t.Fatalf("expected job queued in digest store, got NewJobsAdded=%d queued=%d", summary.NewJobsAdded, len(store.GetEmailJobs()))
	}
}

func TestSanitizeEmailAddress(t *testing.T) {
	cases := []struct {
		input string
		want  string
		ok    bool
	}{
		{"hr@company.com", "hr@company.com", true},
		{"  mailto:hr@company.co.id. ", "hr@company.co.id", true},
		{"HR Team <recruitment@tech.id>", "recruitment@tech.id", true},
		{"invalid-email", "", false},
		{"hr@localhost", "", false},
		{"", "", false},
	}

	for _, tc := range cases {
		got, ok := sanitizeEmailAddress(tc.input)
		if ok != tc.ok || got != tc.want {
			t.Errorf("sanitizeEmailAddress(%q) = (%q, %v), want (%q, %v)", tc.input, got, ok, tc.want, tc.ok)
		}
	}
}

func TestRunnerAutoApplyQueuedEmailJobs(t *testing.T) {
	analyzer := &stubAnalyzer{
		draft: &gemini.ApplicationDraft{
			Subject:    "Berkas Lamaran - Putra",
			EmailDraft: "Dengan hormat,\n\nTerlampir CV saya.",
		},
	}
	mailSvc := &stubMailer{}
	runner, store, historyPath := newTestRunnerSetup(t, true, nil, analyzer, mailSvc)

	// Pre-populate history with one already-applied role
	if err := history.AddEntry(historyPath, "PT Lama", "Junior Backend", "old@lama.id", ""); err != nil {
		t.Fatalf("seed history: %v", err)
	}

	// Queue 4 email jobs: 1 valid, 1 exact duplicate of history, 1 same-email different-title duplicate, 1 invalid email + 1 link job (must remain untouched)
	jobs := []digest.QueuedJob{
		{ID: "j1", Category: "DEV", ApplyType: gemini.ApplyTypeEmail, Company: "PT Baru", Position: "Junior Fullstack", Destination: "hr@baru.co.id"},
		{ID: "j2", Category: "DEV", ApplyType: gemini.ApplyTypeEmail, Company: "PT Lama", Position: "Junior Backend", Destination: "old@lama.id"},
		{ID: "j2b", Category: "DEV", ApplyType: gemini.ApplyTypeEmail, Company: "PT Lama", Position: "Web Developer Fullstack", Destination: "old@lama.id"},
		{ID: "j3", Category: "DEV", ApplyType: gemini.ApplyTypeEmail, Company: "PT Typo", Position: "Frontend Dev", Destination: "not-an-email"},
		{ID: "j4", Category: "DEV", ApplyType: gemini.ApplyTypeLink, Company: "PT Portal", Position: "Web Dev", Destination: "https://portal.example.com"},
	}
	for _, j := range jobs {
		if _, err := store.AddJob(j); err != nil {
			t.Fatalf("add job %s: %v", j.ID, err)
		}
	}

	res, err := runner.AutoApplyQueuedEmailJobs(context.Background())
	if err != nil {
		t.Fatalf("AutoApplyQueuedEmailJobs error: %v", err)
	}

	if res.TotalQueued != 4 {
		t.Errorf("expected TotalQueued=4, got %d", res.TotalQueued)
	}
	if len(res.Sent) != 1 || res.Sent[0].Email != "hr@baru.co.id" {
		t.Errorf("expected 1 sent email to hr@baru.co.id, got %+v", res.Sent)
	}
	if res.SkippedDuplicate != 2 {
		t.Errorf("expected SkippedDuplicate=2, got %d", res.SkippedDuplicate)
	}
	if len(res.Failed) != 1 || res.Failed[0].Company != "PT Typo" {
		t.Errorf("expected 1 failure for PT Typo, got %+v", res.Failed)
	}

	// Permanently invalid email job (j3) should be removed from queue; untouched link job (j4) must remain
	if remEmail := store.GetEmailJobs(); len(remEmail) != 0 {
		t.Errorf("expected permanently invalid j3 to be pruned from email queue, got %+v", remEmail)
	}
	if remManual := store.GetManualJobs(); len(remManual) != 1 || remManual[0].ID != "j4" {
		t.Errorf("expected link job j4 untouched, got %+v", remManual)
	}
}

func TestRunnerRejectsNonExistentDomainEmail(t *testing.T) {
	postText := "Hiring Junior Frontend Developer React Next.js Jakarta kirim CV ke hrd@pinetop.co.id"
	posts := []RawPost{
		{ID: "tg:nxdomain", SourceName: "stub", Text: postText, PublishedAt: time.Now()},
	}

	analyzer := &stubAnalyzer{
		discoveredByPost: map[string]*gemini.DiscoveredJob{
			postText: {
				IsJobAd:     true,
				IsRelevant:  true,
				Category:    "DEV",
				ApplyType:   gemini.ApplyTypeEmail,
				Company:     "PT Pinetop",
				Position:    "Frontend Developer (React Next js)",
				Destination: "hrd@pinetop.co.id",
				Notes:       "React Next.js, Jakarta, Fresh Graduate",
			},
		},
		draft: &gemini.ApplicationDraft{
			Subject:    "Berkas Lamaran",
			EmailDraft: "Halo",
		},
	}

	mailSvc := &stubMailer{}
	runner, store, _ := newTestRunnerSetup(t, true, posts, analyzer, mailSvc)
	runner.emailVerifier = func(_ context.Context, rawEmail string) (string, error) {
		return "", mailer.ErrEmailDomainNotFound
	}

	summary, err := runner.Run(context.Background())
	if err != nil {
		t.Fatalf("runner.Run error: %v", err)
	}
	if summary.AutoApplied != 0 || len(mailSvc.sent) != 0 {
		t.Fatalf("expected 0 sent emails for NXDOMAIN, got auto=%d sent=%d", summary.AutoApplied, len(mailSvc.sent))
	}
	if summary.NewJobsAdded != 0 || len(store.GetEmailJobs()) != 0 {
		t.Fatalf("expected NXDOMAIN job not to be queued, got NewJobsAdded=%d queued=%d", summary.NewJobsAdded, len(store.GetEmailJobs()))
	}
	if analyzer.draftCalls != 0 {
		t.Fatalf("expected 0 draft calls wasted on NXDOMAIN email, got %d", analyzer.draftCalls)
	}
}

func TestRunnerRejectsHallucinatedEmailInTextOnlyPost(t *testing.T) {
	postText := "Hiring Junior Frontend Developer React Next.js Jakarta di PT Pinetop Indonesia. Hubungi kami untuk melamar."
	posts := []RawPost{
		{ID: "tg:hallucinated", SourceName: "stub", Text: postText, PublishedAt: time.Now()},
	}

	analyzer := &stubAnalyzer{
		discoveredByPost: map[string]*gemini.DiscoveredJob{
			postText: {
				IsJobAd:     true,
				IsRelevant:  true,
				Category:    "DEV",
				ApplyType:   gemini.ApplyTypeEmail,
				Company:     "PT Pinetop Indonesia",
				Position:    "Frontend Developer",
				Destination: "hrd@pinetop.co.id",
				Notes:       "React Next.js, Jakarta",
			},
		},
		draft: &gemini.ApplicationDraft{Subject: "Lamaran", EmailDraft: "Halo"},
	}

	mailSvc := &stubMailer{}
	runner, store, _ := newTestRunnerSetup(t, true, posts, analyzer, mailSvc)

	summary, err := runner.Run(context.Background())
	if err != nil {
		t.Fatalf("runner.Run error: %v", err)
	}
	if summary.AutoApplied != 0 || summary.NewJobsAdded != 0 || len(mailSvc.sent) != 0 || len(store.GetEmailJobs()) != 0 {
		t.Fatalf("expected hallucinated email in text-only post to be rejected, got summary=%+v", summary)
	}
}

func TestRunnerAllowsObfuscatedEmailInTextOnlyPost(t *testing.T) {
	postText := "Hiring Junior Frontend Developer React Jakarta kirim CV ke hrd [at] acme [dot] co [dot] id"
	posts := []RawPost{
		{ID: "tg:obfuscated", SourceName: "stub", Text: postText, PublishedAt: time.Now()},
	}

	analyzer := &stubAnalyzer{
		discoveredByPost: map[string]*gemini.DiscoveredJob{
			postText: {
				IsJobAd:     true,
				IsRelevant:  true,
				Category:    "DEV",
				ApplyType:   gemini.ApplyTypeEmail,
				Company:     "PT Acme",
				Position:    "Junior Frontend Developer",
				Destination: "hrd@acme.co.id",
				Notes:       "React, Jakarta",
			},
		},
		draft: &gemini.ApplicationDraft{Subject: "Lamaran", EmailDraft: "Halo"},
	}

	mailSvc := &stubMailer{}
	runner, _, _ := newTestRunnerSetup(t, true, posts, analyzer, mailSvc)

	summary, err := runner.Run(context.Background())
	if err != nil {
		t.Fatalf("runner.Run error: %v", err)
	}
	if summary.AutoApplied != 1 || len(mailSvc.sent) != 1 || mailSvc.sent[0].to != "hrd@acme.co.id" {
		t.Fatalf("expected obfuscated email to pass text check and auto-apply, got summary=%+v sent=%+v", summary, mailSvc.sent)
	}
}

func TestRunnerTempDNSErrorQueuesWithoutAutoApply(t *testing.T) {
	postText := "Hiring Junior Backend Developer Golang Jakarta kirim CV ke hr@tempdns.co.id"
	posts := []RawPost{
		{ID: "tg:tempdns", SourceName: "stub", Text: postText, PublishedAt: time.Now()},
	}

	analyzer := &stubAnalyzer{
		discoveredByPost: map[string]*gemini.DiscoveredJob{
			postText: {
				IsJobAd:     true,
				IsRelevant:  true,
				Category:    "DEV",
				ApplyType:   gemini.ApplyTypeEmail,
				Company:     "PT TempDNS",
				Position:    "Junior Backend Developer",
				Destination: "hr@tempdns.co.id",
				Notes:       "Golang, Jakarta",
			},
		},
		draft: &gemini.ApplicationDraft{Subject: "Lamaran", EmailDraft: "Halo"},
	}

	mailSvc := &stubMailer{}
	runner, store, _ := newTestRunnerSetup(t, true, posts, analyzer, mailSvc)
	runner.emailVerifier = func(_ context.Context, rawEmail string) (string, error) {
		return "", mailer.ErrEmailVerificationTemp
	}

	summary, err := runner.Run(context.Background())
	if err != nil {
		t.Fatalf("runner.Run error: %v", err)
	}
	if summary.AutoApplied != 0 || len(mailSvc.sent) != 0 {
		t.Fatalf("expected no auto-apply on temporary DNS error, got auto=%d sent=%d", summary.AutoApplied, len(mailSvc.sent))
	}
	if summary.NewJobsAdded != 1 || len(store.GetEmailJobs()) != 1 {
		t.Fatalf("expected job queued for later retry on temporary DNS error, got added=%d queued=%d", summary.NewJobsAdded, len(store.GetEmailJobs()))
	}
}

func TestShouldAdmitDiscoveredJob_EmailValidationAndPlaceholders(t *testing.T) {
	cases := []struct {
		name        string
		destination string
		wantAdmit   bool
		wantReason  string
	}{
		{"empty email", "", false, "invalid_email"},
		{"literal EMAIL", "EMAIL", false, "invalid_email"},
		{"missing domain", "recruitment", false, "invalid_email"},
		{"missing TLD", "ashila.khalda@amartek", false, "invalid_email"},
		{"placeholder company.com", "recruitment@company.com", false, "placeholder_email"},
		{"placeholder example.com", "hr@example.com", false, "placeholder_email"},
		{"valid real email", "hrd@amanahcorp.co.id", true, ""},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			admitted, reason := ShouldAdmitDiscoveredJob(&gemini.DiscoveredJob{
				IsJobAd:     true,
				IsRelevant:  true,
				Category:    "DEV",
				ApplyType:   gemini.ApplyTypeEmail,
				Company:     "PT Tech Indonesia",
				Position:    "Junior Backend Developer",
				Destination: tc.destination,
				Notes:       "Golang, Jakarta, Fresh Graduate",
			}, nil)
			if admitted != tc.wantAdmit || reason != tc.wantReason {
				t.Errorf("got (%v, %q), want (%v, %q)", admitted, reason, tc.wantAdmit, tc.wantReason)
			}
		})
	}

	if !isTruncatedEmailInText("Suriyanto@intikom.co", "Kirim CV ke Suriyanto@intikom.co... segera") {
		t.Error("expected truncated email followed by ellipsis to be detected")
	}
	if isTruncatedEmailInText("career@lakukan.co.id", "Kirim CV ke career@lakukan.co.id sebelum Jumat") {
		t.Error("expected complete email not to be flagged as truncated")
	}
}
