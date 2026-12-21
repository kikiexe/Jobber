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
