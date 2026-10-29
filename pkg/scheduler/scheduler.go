package scheduler

import (
	"context"
	"log"
	"time"

	"jobber/pkg/config"
	"jobber/pkg/crawler"
	"jobber/pkg/digest"

	tgbotapi "github.com/go-telegram-bot-api/telegram-bot-api/v5"
)

// GetTargetLocation loads Asia/Jakarta location with UTC+7 fallback.
func GetTargetLocation() *time.Location {
	loc, err := time.LoadLocation("Asia/Jakarta")
	if err == nil {
		return loc
	}
	return time.FixedZone("WIB", 7*60*60)
}

// NextRunDuration calculates the exact time duration until the next occurrence of target hour:minute.
func NextRunDuration(now time.Time, targetHour int, targetMinute int, loc *time.Location) time.Duration {
	nowInLoc := now.In(loc)
	nextRun := time.Date(nowInLoc.Year(), nowInLoc.Month(), nowInLoc.Day(), targetHour, targetMinute, 0, 0, loc)

	if !nextRun.After(nowInLoc) {
		nextRun = nextRun.Add(24 * time.Hour)
	}

	return nextRun.Sub(nowInLoc)
}

type Service struct {
	cfg     *config.Config
	runner  *crawler.Runner
	store   *digest.Store
	bot     *tgbotapi.BotAPI
	loc     *time.Location
}

// NewService creates a new background scheduler service.
func NewService(cfg *config.Config, runner *crawler.Runner, store *digest.Store, bot *tgbotapi.BotAPI) *Service {
	return &Service{
		cfg:    cfg,
		runner: runner,
		store:  store,
		bot:    bot,
		loc:    GetTargetLocation(),
	}
}

// Start launches the periodic background crawler loop and the daily digest schedule loop.
func (s *Service) Start(ctx context.Context) {
	go s.runPeriodicScanLoop(ctx)
	go s.runDailyDigestLoop(ctx)
}

func (s *Service) runPeriodicScanLoop(ctx context.Context) {
	interval := time.Duration(s.cfg.ScanIntervalHours) * time.Hour
	if interval <= 0 {
		interval = 6 * time.Hour
	}

	log.Printf("Scheduler: Periodic background scan loop active (interval: %v)", interval)
	ticker := time.NewTicker(interval)
	defer ticker.Stop()

	for {
		select {
		case <-ctx.Done():
			log.Println("Scheduler: Periodic scan loop stopped")
			return
		case <-ticker.C:
			log.Println("Scheduler: Triggering periodic background scan")
			summary, err := s.runner.Run(ctx)
			if err != nil {
				log.Printf("Scheduler: Periodic scan error: %v", err)
			} else {
				log.Printf("Scheduler: Periodic scan completed. Added %d new jobs from %d inspected posts", summary.NewJobsAdded, summary.InspectedPosts)
			}
		}
	}
}

func (s *Service) runDailyDigestLoop(ctx context.Context) {
	log.Printf("Scheduler: Daily digest loop active for target %02d:%02d WIB", s.cfg.DigestHour, s.cfg.DigestMinute)

	for {
		waitDuration := NextRunDuration(time.Now(), s.cfg.DigestHour, s.cfg.DigestMinute, s.loc)
		log.Printf("Scheduler: Next daily digest scheduled in %v", waitDuration)

		select {
		case <-ctx.Done():
			log.Println("Scheduler: Daily digest loop stopped")
			return
		case <-time.After(waitDuration):
			log.Println("Scheduler: Triggering daily morning refresh scan before sending digest")
			_, _ = s.runner.Run(ctx)

			s.SendDigestToOwner()
		}
	}
}

// SendDigestToOwner dispatches the current pending jobs digest to the owner via Telegram.
func (s *Service) SendDigestToOwner() {
	ownerChatID := s.store.GetOwnerChatID()
	if ownerChatID == 0 {
		log.Println("Scheduler: Cannot send daily digest because OwnerChatID is not registered yet")
		return
	}

	emailJobs := s.store.GetEmailJobs()
	manualJobs := s.store.GetManualJobs()

	if len(emailJobs) == 0 && len(manualJobs) == 0 {
		msg := tgbotapi.NewMessage(ownerChatID, "Pemberitahuan Harian: Belum ada lowongan baru yang sesuai kualifikasi pada pemindaian 24 jam terakhir.")
		s.bot.Send(msg)
		return
	}

	digestText := digest.FormatDailyDigest(emailJobs, manualJobs)
	chunks := digest.SplitTelegramMessages(digestText, digest.MaxTelegramMessageRunes)

	for _, chunk := range chunks {
		msg := tgbotapi.NewMessage(ownerChatID, chunk)
		_, err := s.bot.Send(msg)
		if err != nil {
			log.Printf("Scheduler: Failed to send digest chunk: %v", err)
		}
	}
	log.Printf("Scheduler: Daily digest sent successfully to chat ID %d (%d email, %d manual)", ownerChatID, len(emailJobs), len(manualJobs))
}
