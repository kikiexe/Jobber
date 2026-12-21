package main

import (
	"context"
	"log"
	"os"

	"jobber/pkg/bot"
	"jobber/pkg/config"
	"jobber/pkg/crawler"
	"jobber/pkg/digest"
	"jobber/pkg/gemini"
	"jobber/pkg/httputil"
	"jobber/pkg/mailer"
	"jobber/pkg/scheduler"
	"jobber/pkg/web"

	tgbotapi "github.com/go-telegram-bot-api/telegram-bot-api/v5"
)

const (
	envPath         = ".env"
	historyFilePath = "history.json"
	digestFilePath  = "digest_state.json"
)

func main() {
	if _, err := os.Stat(envPath); os.IsNotExist(err) {
		log.Fatalf("Error: Berkas konfigurasi %s tidak ditemukan.", envPath)
	}

	config.CheckPermissions(envPath)

	cfg, err := config.LoadConfig(envPath)
	if err != nil {
		log.Fatalf("Error: Gagal memuat konfigurasi: %v", err)
	}

	// Validate required CV files
	validateRequiredFiles(cfg)

	// Telegram Bot API client
	tgBot, err := tgbotapi.NewBotAPI(cfg.TelegramBotToken)
	if err != nil {
		log.Fatalf("Failed to initialize Telegram Bot: %v", err)
	}
	tgBot.Debug = false
	log.Printf("Authorized on Telegram account %s", tgBot.Self.UserName)

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	// Gemini Service
	geminiSvc, err := gemini.NewService(ctx, cfg.GeminiAPIKey, cfg.GeminiModel)
	if err != nil {
		log.Fatalf("Failed to initialize Gemini Service: %v", err)
	}

	// Shared HTTP client
	httpClient := httputil.NewClient(httputil.DefaultTimeout)

	// Digest Store
	store, err := digest.NewStore(digestFilePath)
	if err != nil {
		log.Fatalf("Failed to initialize Digest Store: %v", err)
	}

	// Re-validate existing queued jobs against current admission rules (<= 1y, ASEAN, target stacks, blacklist)
	if removed, err := store.PrunePending(func(j digest.QueuedJob) bool {
		return crawler.ShouldAdmitQueuedJob(j, cfg.BlacklistedCompanies)
	}); err != nil {
		log.Printf("Warning: failed to prune existing queued jobs: %v", err)
	} else if removed > 0 {
		log.Printf("Pruned %d existing queued jobs that no longer match admission rules", removed)
	}

	// If cfg has OwnerChatID and store doesn't, register it
	if cfg.OwnerChatID != 0 && store.GetOwnerChatID() == 0 {
		_ = store.SetOwnerChatID(cfg.OwnerChatID)
	}

	// SMTP Mailer Service
	mailSvc := mailer.NewSMTPMailer(cfg.SMTPHost, cfg.SMTPPort, cfg.SMTPUser, cfg.SMTPPass, cfg.DefaultSenderName)

	// Crawler Runner
	runner := crawler.NewRunner(cfg, httpClient, geminiSvc, mailSvc, store, historyFilePath)

	// Background Scheduler Service
	schedulerSvc := scheduler.NewService(cfg, runner, store, tgBot)
	schedulerSvc.Start(ctx)

	// Telegram Bot Event Handler
	botHandler := bot.NewHandler(tgBot, cfg, geminiSvc, httpClient, store, runner, historyFilePath)
	botHandler.RegisterCommands()

	// WebApp & Healthcheck HTTP Server
	webServer := web.NewServer(store, tgBot.Self.UserName, os.Getenv("PORT"))
	webServer.Start()

	// Telegram updates loop
	u := tgbotapi.NewUpdate(0)
	u.Timeout = 60
	updates := tgBot.GetUpdatesChan(u)

	log.Println("Jobber Bot is listening for Telegram updates...")
	for update := range updates {
		botHandler.HandleUpdate(ctx, update)
	}
}

func validateRequiredFiles(cfg *config.Config) {
	required := []struct {
		path string
		desc string
	}{
		{cfg.DevCVPath, "CV Developer PDF"},
		{cfg.DevCVSummaryPath, "Ringkasan CV Developer"},
		{cfg.FnBCVPath, "CV FnB PDF"},
		{cfg.FnBCVSummaryPath, "Ringkasan CV FnB"},
	}

	for _, item := range required {
		if _, err := os.Stat(item.path); os.IsNotExist(err) {
			log.Fatalf("Error: Berkas %s '%s' tidak ditemukan.", item.desc, item.path)
		}
	}

	if cfg.DevPortfolioPath != "" {
		if _, err := os.Stat(cfg.DevPortfolioPath); os.IsNotExist(err) {
			log.Fatalf("Error: Berkas Portofolio Developer '%s' tidak ditemukan.", cfg.DevPortfolioPath)
		}
	}
}
