package config

import (
	"os"
	"path/filepath"
	"testing"
)

func TestLoadConfig(t *testing.T) {
	tempDir, err := os.MkdirTemp("", "jobber_test")
	if err != nil {
		t.Fatalf("failed to create temp dir: %v", err)
	}
	defer os.RemoveAll(tempDir)

	envFile := filepath.Join(tempDir, ".env")
	content := `
# Comment line
TELEGRAM_BOT_TOKEN=test_bot_token
GEMINI_API_KEY=test_api_key
SMTP_HOST=smtp.example.com
SMTP_PORT=587
SMTP_USER=user@example.com
SMTP_PASS=password123
DEFAULT_SENDER_NAME=Test Name
DEV_CV_PATH=cv-dev.pdf
DEV_PORTFOLIO_PATH=portofolio.pptx
DEV_CV_SUMMARY_PATH=cv-dev.md
FNB_CV_PATH=cv-fnb.pdf
FNB_CV_SUMMARY_PATH=cv-fnb.md
ALLOWED_TELEGRAM_USERNAME=test_user
`
	if err := os.WriteFile(envFile, []byte(content), 0600); err != nil {
		t.Fatalf("failed to write test env: %v", err)
	}

	cfg, err := LoadConfig(envFile)
	if err != nil {
		t.Fatalf("unexpected error loading config: %v", err)
	}

	if cfg.TelegramBotToken != "test_bot_token" {
		t.Errorf("expected TelegramBotToken test_bot_token, got %s", cfg.TelegramBotToken)
	}
	if cfg.GeminiAPIKey != "test_api_key" {
		t.Errorf("expected GeminiAPIKey test_api_key, got %s", cfg.GeminiAPIKey)
	}
	if cfg.SMTPHost != "smtp.example.com" {
		t.Errorf("expected SMTPHost smtp.example.com, got %s", cfg.SMTPHost)
	}
	if cfg.SMTPPort != 587 {
		t.Errorf("expected SMTPPort 587, got %d", cfg.SMTPPort)
	}
	if cfg.SMTPUser != "user@example.com" {
		t.Errorf("expected SMTPUser user@example.com, got %s", cfg.SMTPUser)
	}
	if cfg.SMTPPass != "password123" {
		t.Errorf("expected SMTPPass password123, got %s", cfg.SMTPPass)
	}
	if cfg.DefaultSenderName != "Test Name" {
		t.Errorf("expected DefaultSenderName Test Name, got %s", cfg.DefaultSenderName)
	}
	if cfg.DevCVPath != "cv-dev.pdf" {
		t.Errorf("expected DevCVPath cv-dev.pdf, got %s", cfg.DevCVPath)
	}
	if cfg.DevPortfolioPath != "portofolio.pptx" {
		t.Errorf("expected DevPortfolioPath portofolio.pptx, got %s", cfg.DevPortfolioPath)
	}
	if cfg.DevCVSummaryPath != "cv-dev.md" {
		t.Errorf("expected DevCVSummaryPath cv-dev.md, got %s", cfg.DevCVSummaryPath)
	}
	if cfg.FnBCVPath != "cv-fnb.pdf" {
		t.Errorf("expected FnBCVPath cv-fnb.pdf, got %s", cfg.FnBCVPath)
	}
	if cfg.FnBCVSummaryPath != "cv-fnb.md" {
		t.Errorf("expected FnBCVSummaryPath cv-fnb.md, got %s", cfg.FnBCVSummaryPath)
	}
	if cfg.AllowedTelegramUsername != "test_user" {
		t.Errorf("expected AllowedTelegramUsername test_user, got %s", cfg.AllowedTelegramUsername)
	}

	// Verify default values for new fields
	if cfg.OwnerChatID != 0 {
		t.Errorf("expected default OwnerChatID 0, got %d", cfg.OwnerChatID)
	}
	if cfg.DigestHour != 8 {
		t.Errorf("expected default DigestHour 8, got %d", cfg.DigestHour)
	}
	if cfg.DigestMinute != 0 {
		t.Errorf("expected default DigestMinute 0, got %d", cfg.DigestMinute)
	}
	if cfg.ScanIntervalHours != 6 {
		t.Errorf("expected default ScanIntervalHours 6, got %d", cfg.ScanIntervalHours)
	}
	if cfg.MaxPostsPerScan != 15 {
		t.Errorf("expected default MaxPostsPerScan 15, got %d", cfg.MaxPostsPerScan)
	}
	if !cfg.AutoApplyEmail {
		t.Errorf("expected default AutoApplyEmail true, got false")
	}
	if len(cfg.TelegramJobChannels) == 0 {
		t.Errorf("expected non-empty default TelegramJobChannels")
	}
	if len(cfg.SearchQueries) == 0 {
		t.Errorf("expected non-empty default SearchQueries")
	}
}

func TestLoadConfig_OptionalFields(t *testing.T) {
	tempDir, err := os.MkdirTemp("", "jobber_test")
	if err != nil {
		t.Fatalf("failed to create temp dir: %v", err)
	}
	defer os.RemoveAll(tempDir)

	envFile := filepath.Join(tempDir, ".env")
	content := `
TELEGRAM_BOT_TOKEN=test_bot_token
GEMINI_API_KEY=test_api_key
SMTP_HOST=smtp.example.com
SMTP_PORT=587
SMTP_USER=user@example.com
SMTP_PASS=password123
DEV_CV_PATH=cv-dev.pdf
DEV_CV_SUMMARY_PATH=cv-dev.md
FNB_CV_PATH=cv-fnb.pdf
FNB_CV_SUMMARY_PATH=cv-fnb.md
ALLOWED_TELEGRAM_USERNAME=test_user
TELEGRAM_CHAT_ID=123456789
TG_JOB_CHANNELS=@chan1,chan2
JOB_SEARCH_QUERIES=query1|query2
SERPER_API_KEY=serper_test_key
DIGEST_HOUR=9
DIGEST_MINUTE=30
SCAN_INTERVAL_HOURS=4
MAX_POSTS_PER_SCAN=15
AUTO_APPLY_EMAIL=false
`
	if err := os.WriteFile(envFile, []byte(content), 0600); err != nil {
		t.Fatalf("failed to write test env: %v", err)
	}

	cfg, err := LoadConfig(envFile)
	if err != nil {
		t.Fatalf("unexpected error loading config: %v", err)
	}

	if cfg.OwnerChatID != 123456789 {
		t.Errorf("expected OwnerChatID 123456789, got %d", cfg.OwnerChatID)
	}
	if len(cfg.TelegramJobChannels) != 2 || cfg.TelegramJobChannels[0] != "chan1" || cfg.TelegramJobChannels[1] != "chan2" {
		t.Errorf("unexpected TelegramJobChannels: %v", cfg.TelegramJobChannels)
	}
	if len(cfg.SearchQueries) != 2 || cfg.SearchQueries[0] != "query1" || cfg.SearchQueries[1] != "query2" {
		t.Errorf("unexpected SearchQueries: %v", cfg.SearchQueries)
	}
	if cfg.SerperAPIKey != "serper_test_key" {
		t.Errorf("expected SerperAPIKey serper_test_key, got %s", cfg.SerperAPIKey)
	}
	if cfg.DigestHour != 9 {
		t.Errorf("expected DigestHour 9, got %d", cfg.DigestHour)
	}
	if cfg.DigestMinute != 30 {
		t.Errorf("expected DigestMinute 30, got %d", cfg.DigestMinute)
	}
	if cfg.ScanIntervalHours != 4 {
		t.Errorf("expected ScanIntervalHours 4, got %d", cfg.ScanIntervalHours)
	}
	if cfg.MaxPostsPerScan != 15 {
		t.Errorf("expected MaxPostsPerScan 15, got %d", cfg.MaxPostsPerScan)
	}
	if cfg.AutoApplyEmail {
		t.Errorf("expected AutoApplyEmail false, got true")
	}
}

func TestResolveCVAssets(t *testing.T) {
	cfg := &Config{
		DevCVPath:        "path/to/dev.pdf",
		DevPortfolioPath: "path/to/portfolio.pdf",
		FnBCVPath:        "path/to/fnb.pdf",
	}

	labelDev, cvDev, attachDev := cfg.ResolveCVAssets("DEV")
	if labelDev != "Software / Fullstack Developer" || cvDev != "path/to/dev.pdf" || len(attachDev) != 2 {
		t.Errorf("unexpected DEV resolve: label=%s cv=%s attach=%v", labelDev, cvDev, attachDev)
	}

	labelFnb, cvFnb, attachFnb := cfg.ResolveCVAssets("FNB")
	if labelFnb != "Barista / Food & Beverage" || cvFnb != "path/to/fnb.pdf" || len(attachFnb) != 1 {
		t.Errorf("unexpected FNB resolve: label=%s cv=%s attach=%v", labelFnb, cvFnb, attachFnb)
	}
}

func TestLoadConfig_MissingKeys(t *testing.T) {
	tempDir, err := os.MkdirTemp("", "jobber_test")
	if err != nil {
		t.Fatalf("failed to create temp dir: %v", err)
	}
	defer os.RemoveAll(tempDir)

	envFile := filepath.Join(tempDir, ".env")
	content := `
GEMINI_API_KEY=test_api_key
`
	if err := os.WriteFile(envFile, []byte(content), 0600); err != nil {
		t.Fatalf("failed to write test env: %v", err)
	}

	_, err = LoadConfig(envFile)
	if err == nil {
		t.Error("expected error due to missing keys, got nil")
	}
}
