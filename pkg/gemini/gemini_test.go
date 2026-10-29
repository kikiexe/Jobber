package gemini

import (
	"encoding/json"
	"errors"
	"testing"
	"time"
)

func TestParseResponseJSON(t *testing.T) {
	tests := []struct {
		name    string
		input   string
		wantErr bool
	}{
		{
			name: "valid json",
			input: `{
				"company": "Example Co",
				"position": "Go Developer",
				"email": "hr@example.com",
				"subject": "Application for Go Developer",
				"email_draft": "Hello, this is my draft email."
			}`,
			wantErr: false,
		},
		{
			name: "invalid json syntax",
			input: `{
				"company": "Example Co",
				"position": "Go Developer",
				"email": "hr@example.com",
				"subject": "Application for Go Developer"
				"email_draft": "Hello, this is my draft email."
			}`,
			wantErr: true,
		},
		{
			name: "extra fields",
			input: `{
				"company": "Example Co",
				"position": "Go Developer",
				"email": "hr@example.com",
				"subject": "Application for Go Developer",
				"email_draft": "Hello.",
				"random_field": "extra value"
			}`,
			wantErr: false,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var details JobDetails
			err := json.Unmarshal([]byte(tt.input), &details)
			if (err != nil) != tt.wantErr {
				t.Errorf("json.Unmarshal() error = %v, wantErr = %v", err, tt.wantErr)
				return
			}
			if !tt.wantErr {
				if details.Company != "Example Co" {
					t.Errorf("expected company Example Co, got %s", details.Company)
				}
				if details.Position != "Go Developer" {
					t.Errorf("expected position Go Developer, got %s", details.Position)
				}
			}
		})
	}
}

func TestParseDiscoveredJobJSON(t *testing.T) {
	input := `{
		"is_job_ad": true,
		"is_relevant": true,
		"category": "DEV",
		"apply_type": "EMAIL",
		"company": "Tech Corp",
		"position": "Backend Engineer",
		"destination": "jobs@techcorp.com",
		"subject_hint": "BE - Candidate Name",
		"notes": "Remote, Go and PostgreSQL"
	}`

	var discovered DiscoveredJob
	if err := json.Unmarshal([]byte(input), &discovered); err != nil {
		t.Fatalf("failed to unmarshal DiscoveredJob: %v", err)
	}

	if !discovered.IsJobAd || !discovered.IsRelevant {
		t.Errorf("expected true flags, got ad=%v relevant=%v", discovered.IsJobAd, discovered.IsRelevant)
	}
	if discovered.Category != "DEV" {
		t.Errorf("expected DEV, got %s", discovered.Category)
	}
	if discovered.ApplyType != ApplyTypeEmail {
		t.Errorf("expected EMAIL, got %s", discovered.ApplyType)
	}
	if discovered.Destination != "jobs@techcorp.com" {
		t.Errorf("expected jobs@techcorp.com, got %s", discovered.Destination)
	}
}

func TestParseApplicationDraftJSON(t *testing.T) {
	input := `{
		"subject": "Berkas Lamaran - Fullstack Developer",
		"email_draft": "Dengan hormat,\n\nSehubungan dengan..."
	}`

	var draft ApplicationDraft
	if err := json.Unmarshal([]byte(input), &draft); err != nil {
		t.Fatalf("failed to unmarshal ApplicationDraft: %v", err)
	}

	if draft.Subject != "Berkas Lamaran - Fullstack Developer" {
		t.Errorf("unexpected subject: %s", draft.Subject)
	}
}

func TestDetectMIMEType(t *testing.T) {
	tests := []struct {
		path     string
		expected string
	}{
		{"image.jpg", "image/jpeg"},
		{"image.jpeg", "image/jpeg"},
		{"IMAGE.PNG", "image/png"},
		{"doc.webp", "image/webp"},
		{"doc.pdf", ""},
	}

	for _, tt := range tests {
		res := detectMIMEType(tt.path)
		if res != tt.expected {
			t.Errorf("detectMIMEType(%s) = %s, expected %s", tt.path, res, tt.expected)
		}
	}
}

func TestClassifyGeminiError(t *testing.T) {
	dailyQuotaErr := errors.New("Error 429, Message: You exceeded your current quota.\n* Quota exceeded for metric: generativelanguage.googleapis.com/generate_content_free_tier_requests, limit: 20, model: gemini-3.6-flash, description: Generate content requests per day limit exceeded on Free Tier.\nPlease retry in 7h27m28.756718606s., Status: RESOURCE_EXHAUSTED, Details: [quotaId:GenerateRequestsPerDayPerProjectPerModel-FreeTier]")
	minuteQuotaErr := errors.New("Error 429, Message: You exceeded your current quota.\nPlease retry in 29.26788614s., Status: RESOURCE_EXHAUSTED, Details: [quotaId:GenerateRequestsPerMinutePerProjectPerModel-FreeTier]")
	deprecatedErr := errors.New("Error 404, Message: This model models/gemini-2.5-flash is no longer available to new users., Status: NOT_FOUND")
	overloadErr := errors.New("Error 503, Message: This model is currently experiencing high demand. Spikes in demand are usually temporary., Status: UNAVAILABLE")

	skip, cd := classifyGeminiError(nil)
	if skip || cd != 0 {
		t.Fatalf("expected (false, 0) for nil error, got (%v, %v)", skip, cd)
	}

	skip, cd = classifyGeminiError(deprecatedErr)
	if !skip || cd != deprecatedModelCooldown {
		t.Errorf("expected (true, %v) for 404 deprecated model, got (%v, %v)", deprecatedModelCooldown, skip, cd)
	}

	skip, cd = classifyGeminiError(dailyQuotaErr)
	if !skip || cd < 7*time.Hour+27*time.Minute {
		t.Errorf("expected daily quota skip=true and >7h27m cooldown, got (%v, %v)", skip, cd)
	}

	skip, cd = classifyGeminiError(minuteQuotaErr)
	if !skip || cd < 30*time.Second || cd > 32*time.Second {
		t.Errorf("expected minute quota skip=true and ~30.26s cooldown, got (%v, %v)", skip, cd)
	}

	skip, cd = classifyGeminiError(errors.New("Error 429, Status: RESOURCE_EXHAUSTED"))
	if !skip || cd != defaultMinuteCooldown {
		t.Errorf("expected fallback minute cooldown %v, got (%v, %v)", defaultMinuteCooldown, skip, cd)
	}

	skip, cd = classifyGeminiError(overloadErr)
	if skip || cd != 0 {
		t.Errorf("expected (false, 0) on first 503 error, got (%v, %v)", skip, cd)
	}
	if !isTransientOverloadError(overloadErr) {
		t.Errorf("expected isTransientOverloadError(overloadErr) = true")
	}
}

func TestModelCooldownState(t *testing.T) {
	svc := &Service{
		models:        []string{"gemini-3.8-flash", "gemini-3.7-flash"},
		cooldownUntil: make(map[string]time.Time),
	}

	now := time.Now()
	if cooling, _ := svc.isModelCoolingDown("gemini-3.8-flash", now); cooling {
		t.Fatalf("expected model not cooling down initially")
	}

	svc.setModelCooldown("gemini-3.8-flash", 30*time.Second)
	if shortest := svc.shortestRemainingCooldown(time.Now()); shortest != 0 {
		t.Errorf("expected shortestRemainingCooldown = 0 while gemini-3.7-flash is free, got %v", shortest)
	}

	svc.setModelCooldown("gemini-3.7-flash", 10*time.Second)
	shortest := svc.shortestRemainingCooldown(time.Now())
	if shortest <= 0 || shortest > 11*time.Second {
		t.Errorf("expected shortestRemainingCooldown ~10s when all models cooling down, got %v", shortest)
	}

	future := time.Now().Add(35 * time.Second)
	if cooling, _ := svc.isModelCoolingDown("gemini-3.8-flash", future); cooling {
		t.Errorf("expected cooldown to expire after 35s")
	}
}
