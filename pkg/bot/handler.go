package bot

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/http"
	"os"
	"strconv"
	"strings"
	"sync"

	"jobber/pkg/config"
	"jobber/pkg/crawler"
	"jobber/pkg/digest"
	"jobber/pkg/gemini"
	"jobber/pkg/history"
	"jobber/pkg/httputil"
	"jobber/pkg/mailer"

	tgbotapi "github.com/go-telegram-bot-api/telegram-bot-api/v5"
)

type PendingJob struct {
	SourceJobID      string
	Company          string
	Position         string
	Email            string
	Subject          string
	EmailDraft       string
	SelectedCVPath   string
	AttachmentsPaths []string
	ImageHash        string
	IsSending        bool
}

type Handler struct {
	bot         *tgbotapi.BotAPI
	cfg         *config.Config
	geminiSvc   *gemini.Service
	client      *httputil.Client
	store       *digest.Store
	runner      *crawler.Runner
	historyPath string

	pendingJobs map[int64]*PendingJob
	pendingMu   sync.Mutex
}

// NewHandler creates a bot event router and message handler.
func NewHandler(
	bot *tgbotapi.BotAPI,
	cfg *config.Config,
	geminiSvc *gemini.Service,
	client *httputil.Client,
	store *digest.Store,
	runner *crawler.Runner,
	historyPath string,
) *Handler {
	return &Handler{
		bot:         bot,
		cfg:         cfg,
		geminiSvc:   geminiSvc,
		client:      client,
		store:       store,
		runner:      runner,
		historyPath: historyPath,
		pendingJobs: make(map[int64]*PendingJob),
	}
}

// RegisterCommands synchronizes the bot command menu with Telegram servers on startup.
func (h *Handler) RegisterCommands() {
	cmdCfg := tgbotapi.NewSetMyCommands(
		tgbotapi.BotCommand{Command: "start", Description: "Panduan dan status bot"},
		tgbotapi.BotCommand{Command: "scan", Description: "Pindai lowongan kerja terbaru sekarang"},
		tgbotapi.BotCommand{Command: "applyall", Description: "Kirim email otomatis semua loker email di antrean"},
		tgbotapi.BotCommand{Command: "digest", Description: "Buka ringkasan dan dashboard lowongan"},
		tgbotapi.BotCommand{Command: "dismiss", Description: "Bersihkan daftar antrean lowongan"},
		tgbotapi.BotCommand{Command: "edit", Description: "Sunting email, subjek, atau draf lamaran"},
		tgbotapi.BotCommand{Command: "clear", Description: "Hapus sesi draf lamaran aktif"},
	)
	if _, err := h.bot.Request(cmdCfg); err != nil {
		log.Printf("Bot: Warning failed to register command menu: %v", err)
	}

	h.SetChatMenuButtonWebApp("https://jobber-bot.duckdns.org")
}

// SetChatMenuButtonWebApp sets the Telegram persistent menu button to open the Mini App.
func (h *Handler) SetChatMenuButtonWebApp(webAppURL string) {
	payload := map[string]interface{}{
		"menu_button": map[string]interface{}{
			"type": "web_app",
			"text": "Dashboard Loker",
			"web_app": map[string]string{
				"url": webAppURL,
			},
		},
	}
	body, err := json.Marshal(payload)
	if err != nil {
		return
	}
	endpoint := fmt.Sprintf("https://api.telegram.org/bot%s/setChatMenuButton", h.bot.Token)
	resp, err := http.Post(endpoint, "application/json", bytes.NewBuffer(body))
	if err != nil {
		log.Printf("Bot: Warning failed to set chat menu button: %v", err)
		return
	}
	defer resp.Body.Close()
	log.Printf("Bot: Successfully registered WebApp ChatMenuButton -> %s", webAppURL)
}

// HandleUpdate routes incoming updates from Telegram.
func (h *Handler) HandleUpdate(ctx context.Context, update tgbotapi.Update) {
	if update.Message != nil {
		if update.Message.From == nil || !strings.EqualFold(update.Message.From.UserName, h.cfg.AllowedTelegramUsername) {
			return
		}

		// Auto-register OwnerChatID
		if h.store.GetOwnerChatID() != update.Message.Chat.ID {
			_ = h.store.SetOwnerChatID(update.Message.Chat.ID)
			log.Printf("Bot: Auto-registered OwnerChatID: %d for user @%s", update.Message.Chat.ID, update.Message.From.UserName)
		}

		h.handleMessage(ctx, update.Message)
	} else if update.CallbackQuery != nil {
		if update.CallbackQuery.From == nil || !strings.EqualFold(update.CallbackQuery.From.UserName, h.cfg.AllowedTelegramUsername) {
			return
		}
		h.handleCallbackQuery(update.CallbackQuery)
	}
}

func (h *Handler) handleMessage(ctx context.Context, msg *tgbotapi.Message) {
	chatID := msg.Chat.ID
	text := strings.TrimSpace(msg.Text)

	// Clear session
	if text == "/clear" || text == ".clear" {
		h.pendingMu.Lock()
		delete(h.pendingJobs, chatID)
		h.pendingMu.Unlock()
		h.bot.Send(tgbotapi.NewMessage(chatID, "Sesi aktif berhasil dibersihkan."))
		return
	}

	// Dismiss current digest queue
	if text == "/dismiss" || text == ".dismiss" {
		if err := h.store.ClearPendingJobs(); err != nil {
			h.bot.Send(tgbotapi.NewMessage(chatID, fmt.Sprintf("Gagal membersihkan daftar antrean: %v", err)))
			return
		}
		h.bot.Send(tgbotapi.NewMessage(chatID, "Daftar antrean lowongan berhasil dibersihkan."))
		return
	}

	// Edit command
	if strings.HasPrefix(text, "/edit ") || strings.HasPrefix(text, ".edit ") {
		h.handleEditCommand(ctx, chatID, text)
		return
	}

	// Apply command: /apply_1, /apply_2, /apply 1
	if strings.HasPrefix(text, "/apply_") || strings.HasPrefix(text, "/apply ") {
		h.handleApplyCommand(ctx, chatID, text)
		return
	}

	// Commands
	if msg.IsCommand() {
		switch msg.Command() {
		case "start":
			args := msg.CommandArguments()
			if strings.HasPrefix(args, "apply_") {
				h.handleApplyCommand(ctx, chatID, "/apply "+strings.TrimPrefix(args, "apply_"))
				return
			}

			reply := `Halo! Selamat datang di Jobber Bot.

Fitur yang tersedia:
1. Otomatis: Pencarian lowongan kerja aktif setiap hari dengan rekap jam 08:00 WIB.
2. Manual: Kirimkan foto screenshot iklan lowongan kerja ke chat ini untuk langsung dianalisis.
3. Mini App: Buka menu "Dashboard Loker" di pojok kiri bawah untuk melihat dan mencari lowongan dengan antarmuka bersih.

Daftar Perintah:
- /scan : Memulai pemindaian sumber lowongan sekarang secara mandiri
- /applyall : Mengirim email otomatis ke semua lowongan email yang masih di antrean
- /digest : Menampilkan ringkasan dan tombol Mini App lowongan
- /apply_<ID> : Membuat draf email lamaran untuk lowongan tertentu
- /dismiss : Membersihkan daftar antrean lowongan saat ini
- /edit <email/subject/body> <nilai_baru> : Mengoreksi draf lamaran
- /clear : Menghapus sesi transaksi aktif`
			h.bot.Send(tgbotapi.NewMessage(chatID, reply))
			return

		case "scan":
			go h.runManualScan(ctx, chatID)
			return

		case "applyall":
			go h.runApplyAll(ctx, chatID)
			return

		case "digest":
			h.showDigest(chatID)
			return

		default:
			h.bot.Send(tgbotapi.NewMessage(chatID, "Perintah tidak dikenal. Ketik /start untuk panduan penggunaan."))
			return
		}
	}

	// Photo submission
	if len(msg.Photo) > 0 {
		h.handlePhotoSubmission(ctx, chatID, msg.Photo)
		return
	}

	h.bot.Send(tgbotapi.NewMessage(chatID, "Kirimkan gambar/screenshot lowongan kerja atau ketik /scan untuk memindai loker otomatis."))
}

func (h *Handler) handleEditCommand(ctx context.Context, chatID int64, text string) {
	parts := strings.SplitN(text, " ", 3)
	if len(parts) < 3 {
		h.bot.Send(tgbotapi.NewMessage(chatID, "Format salah. Gunakan: /edit <email/subject/body> <nilai_baru>"))
		return
	}

	field := strings.ToLower(parts[1])
	value := parts[2]

	var warnText []string
	if field == "email" {
		if verified, err := mailer.VerifyEmail(ctx, value); err != nil {
			warnText = append(warnText, fmt.Sprintf("WARNING: Email '%s' gagal verifikasi DNS/MX (%v). Perbaiki dengan /edit email <email_valid> sebelum mengirim.", value, err))
		} else {
			value = verified
		}
	}

	h.pendingMu.Lock()
	pending, exists := h.pendingJobs[chatID]
	if !exists {
		h.pendingMu.Unlock()
		h.bot.Send(tgbotapi.NewMessage(chatID, "Tidak ada transaksi aktif untuk disunting. Silakan pilih lowongan atau kirim gambar terlebih dahulu."))
		return
	}

	switch field {
	case "email":
		pending.Email = value
	case "subject":
		pending.Subject = value
	case "body":
		pending.EmailDraft = value
	default:
		h.pendingMu.Unlock()
		h.bot.Send(tgbotapi.NewMessage(chatID, "Bidang tidak dikenal. Pilih salah satu: email, subject, body"))
		return
	}

	pCopy := *pending
	h.pendingMu.Unlock()

	h.sendDraftPreview(chatID, pCopy, warnText, true)
}

func (h *Handler) handleApplyCommand(ctx context.Context, chatID int64, text string) {
	var targetStr string
	if strings.HasPrefix(text, "/apply_") {
		targetStr = strings.TrimPrefix(text, "/apply_")
	} else {
		targetStr = strings.TrimSpace(strings.TrimPrefix(text, "/apply"))
	}
	targetStr = strings.TrimSpace(targetStr)
	if targetStr == "" {
		h.bot.Send(tgbotapi.NewMessage(chatID, "Parameter lowongan tidak valid. Contoh penggunaan: /apply_1 atau klik dari Mini App."))
		return
	}

	emailJobs := h.store.GetEmailJobs()
	var selectedJob digest.QueuedJob
	var found bool

	// 1. Try numeric index (backward compatibility with chat messages)
	if idx, err := strconv.Atoi(targetStr); err == nil && idx >= 1 {
		if idx <= len(emailJobs) {
			selectedJob = emailJobs[idx-1]
			found = true
		} else {
			h.bot.Send(tgbotapi.NewMessage(chatID, fmt.Sprintf("Nomor %d tidak ditemukan di antrean email (total tersedia: %d).", idx, len(emailJobs))))
			return
		}
	} else {
		// 2. Try unique Job ID / short hash lookup (guarantees immunity to index shifting)
		job, ok := h.store.GetJobByID(targetStr)
		if ok && job.ApplyType == gemini.ApplyTypeEmail {
			selectedJob = job
			found = true
		}
	}

	if !found {
		h.bot.Send(tgbotapi.NewMessage(chatID, fmt.Sprintf("Lowongan '%s' tidak ditemukan di antrean email aktif.", targetStr)))
		return
	}

	statusMsg, _ := h.bot.Send(tgbotapi.NewMessage(chatID, fmt.Sprintf("Menyiapkan draf email lamaran untuk %s di %s...", selectedJob.Position, selectedJob.Company)))

	devSummaryBytes, err := os.ReadFile(h.cfg.DevCVSummaryPath)
	if err != nil {
		h.updateStatus(chatID, statusMsg.MessageID, fmt.Sprintf("Error membaca file CV Developer: %v", err))
		return
	}
	fnbSummaryBytes, err := os.ReadFile(h.cfg.FnBCVSummaryPath)
	if err != nil {
		h.updateStatus(chatID, statusMsg.MessageID, fmt.Sprintf("Error membaca file CV FnB: %v", err))
		return
	}

	draft, err := h.geminiSvc.GenerateApplicationDraft(
		ctx,
		selectedJob.Category,
		selectedJob.Company,
		selectedJob.Position,
		selectedJob.SubjectHint,
		selectedJob.Notes,
		selectedJob.RawText,
		string(devSummaryBytes),
		string(fnbSummaryBytes),
	)
	if err != nil {
		h.updateStatus(chatID, statusMsg.MessageID, fmt.Sprintf("Error membuat draf lamaran: %v", err))
		return
	}

	_, selectedCV, attachments := h.cfg.ResolveCVAssets(selectedJob.Category)

	// Check history duplicate and verify destination email DNS/MX
	entries, _ := history.LoadHistory(h.historyPath)
	var warnText []string
	targetEmail := selectedJob.Destination
	if verified, err := mailer.VerifyEmail(ctx, targetEmail); err != nil {
		warnText = append(warnText, fmt.Sprintf("WARNING: Email '%s' gagal verifikasi DNS/MX (%v). Perbaiki dengan /edit email <email_valid> sebelum mengirim.", targetEmail, err))
	} else {
		targetEmail = verified
	}
	_, hasContact := history.CheckDuplicate(entries, "", targetEmail, selectedJob.Position)
	if hasContact {
		warnText = append(warnText, fmt.Sprintf("WARNING: Anda terdeteksi sudah pernah melamar posisi '%s' ke email '%s' sebelumnya.", selectedJob.Position, targetEmail))
	}

	pJob := PendingJob{
		SourceJobID:      selectedJob.ID,
		Company:          selectedJob.Company,
		Position:         selectedJob.Position,
		Email:            targetEmail,
		Subject:          draft.Subject,
		EmailDraft:       draft.EmailDraft,
		SelectedCVPath:   selectedCV,
		AttachmentsPaths: attachments,
	}

	h.pendingMu.Lock()
	h.pendingJobs[chatID] = &pJob
	h.pendingMu.Unlock()

	h.bot.Send(tgbotapi.NewDeleteMessage(chatID, statusMsg.MessageID))
	h.sendDraftPreview(chatID, pJob, warnText, false)
}

func (h *Handler) handlePhotoSubmission(ctx context.Context, chatID int64, photos []tgbotapi.PhotoSize) {
	statusMsg, _ := h.bot.Send(tgbotapi.NewMessage(chatID, "Menerima gambar lowongan kerja. Sedang memproses analisis..."))

	photo := photos[len(photos)-1]
	fileURL, err := h.bot.GetFileDirectURL(photo.FileID)
	if err != nil {
		h.updateStatus(chatID, statusMsg.MessageID, fmt.Sprintf("Error mendapatkan URL file Telegram: %v", err))
		return
	}

	h.updateStatus(chatID, statusMsg.MessageID, "Mengunduh gambar ke memori...")
	imageBytes, mimeType, err := h.client.GetBytes(ctx, fileURL, httputil.MaxImageBytes)
	if err != nil {
		h.updateStatus(chatID, statusMsg.MessageID, fmt.Sprintf("Error mengunduh gambar: %v", err))
		return
	}

	imgHash := history.ComputeSHA256Bytes(imageBytes)

	entries, err := history.LoadHistory(h.historyPath)
	var warnText []string
	if err == nil {
		hasImage, _ := history.CheckDuplicate(entries, imgHash, "", "")
		if hasImage {
			warnText = append(warnText, "WARNING: Gambar lowongan ini terdeteksi sudah pernah Anda proses sebelumnya.")
		}
	}

	h.updateStatus(chatID, statusMsg.MessageID, "Membaca data CV dan menganalisis lowongan kerja dengan AI...")

	devSummaryBytes, err := os.ReadFile(h.cfg.DevCVSummaryPath)
	if err != nil {
		h.updateStatus(chatID, statusMsg.MessageID, fmt.Sprintf("Error membaca file CV Developer: %v", err))
		return
	}
	fnbSummaryBytes, err := os.ReadFile(h.cfg.FnBCVSummaryPath)
	if err != nil {
		h.updateStatus(chatID, statusMsg.MessageID, fmt.Sprintf("Error membaca file CV FnB: %v", err))
		return
	}

	details, err := h.geminiSvc.ExtractJobDetails(ctx, imageBytes, mimeType, string(devSummaryBytes), string(fnbSummaryBytes))
	if err != nil {
		h.updateStatus(chatID, statusMsg.MessageID, fmt.Sprintf("Error menganalisis lowongan: %v", err))
		return
	}

	_, selectedCV, attachments := h.cfg.ResolveCVAssets(details.Category)

	targetEmail := details.Email
	if verified, err := mailer.VerifyEmail(ctx, targetEmail); err != nil {
		warnText = append(warnText, fmt.Sprintf("WARNING: Email '%s' gagal verifikasi DNS/MX (%v). Perbaiki dengan /edit email <email_valid> sebelum mengirim.", targetEmail, err))
	} else {
		targetEmail = verified
	}

	_, hasContact := history.CheckDuplicate(entries, "", targetEmail, details.Position)
	if hasContact {
		warnText = append(warnText, fmt.Sprintf("WARNING: Anda terdeteksi sudah pernah melamar posisi '%s' ke email '%s' sebelumnya.", details.Position, targetEmail))
	}

	pJob := PendingJob{
		Company:          details.Company,
		Position:         details.Position,
		Email:            targetEmail,
		Subject:          details.Subject,
		EmailDraft:       details.EmailDraft,
		SelectedCVPath:   selectedCV,
		AttachmentsPaths: attachments,
		ImageHash:        imgHash,
	}

	h.pendingMu.Lock()
	h.pendingJobs[chatID] = &pJob
	h.pendingMu.Unlock()

	h.bot.Send(tgbotapi.NewDeleteMessage(chatID, statusMsg.MessageID))
	h.sendDraftPreview(chatID, pJob, warnText, false)
}

func (h *Handler) sendDraftPreview(chatID int64, pending PendingJob, warnText []string, isUpdated bool) {
	var sb strings.Builder
	if len(warnText) > 0 {
		sb.WriteString(strings.Join(warnText, "\n"))
		sb.WriteString("\n\n")
	}

	header := "=== DETAIL LOWONGAN ==="
	if isUpdated {
		header = "=== DETAIL LOWONGAN (UPDATED) ==="
	}

	sb.WriteString(fmt.Sprintf("%s\nPerusahaan: %s\nPosisi: %s\nEmail Tujuan: %s\nSubjek: %s\n=======================\n\n*** DRAFT EMAIL LAMARAN ***\n%s\n***************************",
		header, pending.Company, pending.Position, pending.Email, pending.Subject, pending.EmailDraft))

	replyMsg := tgbotapi.NewMessage(chatID, sb.String())
	replyMsg.ReplyMarkup = tgbotapi.NewInlineKeyboardMarkup(
		tgbotapi.NewInlineKeyboardRow(
			tgbotapi.NewInlineKeyboardButtonData("Accept (Kirim)", "accept"),
			tgbotapi.NewInlineKeyboardButtonData("Deny (Batal)", "deny"),
		),
	)
	h.bot.Send(replyMsg)
}

func (h *Handler) handleCallbackQuery(cb *tgbotapi.CallbackQuery) {
	if cb == nil || cb.Message == nil {
		return
	}
	chatID := cb.Message.Chat.ID
	messageID := cb.Message.MessageID

	callback := tgbotapi.NewCallback(cb.ID, "")
	h.bot.Request(callback)

	h.pendingMu.Lock()
	pending, exists := h.pendingJobs[chatID]
	if !exists {
		h.pendingMu.Unlock()
		h.bot.Send(tgbotapi.NewMessage(chatID, "Tidak ada transaksi aktif yang sedang menunggu konfirmasi Anda."))
		return
	}

	if pending.IsSending {
		h.pendingMu.Unlock()
		return
	}

	if cb.Data == "accept" {
		pending.IsSending = true
	}
	pCopy := *pending
	h.pendingMu.Unlock()

	switch cb.Data {
	case "accept":
		go h.sendApplicationAsync(chatID, messageID, pCopy)

	case "deny":
		edit := tgbotapi.NewEditMessageText(chatID, messageID, "=== STATUS: DIRETUR / DIBATALKAN ===")
		h.bot.Send(edit)

		h.pendingMu.Lock()
		delete(h.pendingJobs, chatID)
		h.pendingMu.Unlock()
	}
}

func (h *Handler) sendApplicationAsync(chatID int64, messageID int, pCopy PendingJob) {
	log.Printf("Bot: Starting SMTP email transmission for %s to %s", pCopy.Position, pCopy.Email)
	statusMsg, _ := h.bot.Send(tgbotapi.NewMessage(chatID, fmt.Sprintf("Mengirim email lamaran ke %s...", pCopy.Email)))

	mailSvc := mailer.NewSMTPMailer(h.cfg.SMTPHost, h.cfg.SMTPPort, h.cfg.SMTPUser, h.cfg.SMTPPass, h.cfg.DefaultSenderName)
	err := mailSvc.SendEmail(pCopy.Email, pCopy.Subject, pCopy.EmailDraft, pCopy.AttachmentsPaths...)
	if err != nil {
		log.Printf("Bot: Failed to send email to %s: %v", pCopy.Email, err)
		h.bot.Send(tgbotapi.NewDeleteMessage(chatID, statusMsg.MessageID))
		h.bot.Send(tgbotapi.NewMessage(chatID, fmt.Sprintf("Gagal mengirim email: %v", err)))

		h.pendingMu.Lock()
		if p, ok := h.pendingJobs[chatID]; ok {
			p.IsSending = false
		}
		h.pendingMu.Unlock()
		return
	}

	log.Printf("Bot: Email successfully sent to %s", pCopy.Email)
	h.bot.Send(tgbotapi.NewDeleteMessage(chatID, statusMsg.MessageID))

	err = history.AddEntry(h.historyPath, pCopy.Company, pCopy.Position, pCopy.Email, pCopy.ImageHash)
	if err != nil {
		log.Printf("Warning: Failed to log history: %v", err)
	}

	if pCopy.SourceJobID != "" {
		_ = h.store.RemoveJobByID(pCopy.SourceJobID)
	}

	edit := tgbotapi.NewEditMessageText(chatID, messageID, fmt.Sprintf("=== STATUS: EMAIL TERKIRIM ===\n\nLamaran untuk posisi '%s' di '%s' telah berhasil dikirimkan ke %s.", pCopy.Position, pCopy.Company, pCopy.Email))
	h.bot.Send(edit)

	h.pendingMu.Lock()
	delete(h.pendingJobs, chatID)
	h.pendingMu.Unlock()
}

func (h *Handler) runManualScan(ctx context.Context, chatID int64) {
	statusMsg, _ := h.bot.Send(tgbotapi.NewMessage(chatID, "Memulai pemindaian sumber lowongan kerja... Mohon tunggu."))

	summary, err := h.runner.Run(ctx)
	if err != nil {
		if errors.Is(err, crawler.ErrScanInProgress) {
			h.updateStatus(chatID, statusMsg.MessageID, "Proses pemindaian sedang berjalan di latar belakang. Silakan tunggu hingga selesai.")
			return
		}
		h.updateStatus(chatID, statusMsg.MessageID, fmt.Sprintf("Pemindaian gagal: %v", err))
		return
	}

	h.bot.Send(tgbotapi.NewDeleteMessage(chatID, statusMsg.MessageID))

	var sb strings.Builder
	sb.WriteString(fmt.Sprintf("Pemindaian selesai.\nTotal postingan dipindai: %d\nPostingan dianalisis AI: %d\nLamaran email terkirim otomatis: %d\nLowongan baru masuk antrean: %d\nSudah pernah dilihat sebelumnya: %d",
		summary.TotalFetched, summary.InspectedPosts, summary.AutoApplied, summary.NewJobsAdded, summary.SkippedSeen))
	if summary.AutoApplyFailed > 0 {
		sb.WriteString(fmt.Sprintf("\nGagal kirim otomatis (masuk antrean): %d", summary.AutoApplyFailed))
	}
	if len(summary.AutoAppliedJobs) > 0 {
		sb.WriteString("\n\nDaftar email terkirim otomatis:")
		for i, job := range summary.AutoAppliedJobs {
			sb.WriteString(fmt.Sprintf("\n%d. %s - %s (%s)", i+1, job.Position, job.Company, job.Email))
		}
	}
	h.bot.Send(tgbotapi.NewMessage(chatID, sb.String()))

	h.showDigest(chatID)
}

func (h *Handler) runApplyAll(ctx context.Context, chatID int64) {
	queued := h.store.GetEmailJobs()
	if len(queued) == 0 {
		h.bot.Send(tgbotapi.NewMessage(chatID, "Tidak ada lowongan jalur email di antrean saat ini."))
		return
	}

	statusMsg, _ := h.bot.Send(tgbotapi.NewMessage(chatID, fmt.Sprintf("Memproses pengiriman email otomatis untuk %d lowongan di antrean... Mohon tunggu.", len(queued))))

	res, err := h.runner.AutoApplyQueuedEmailJobs(ctx)
	if err != nil {
		if errors.Is(err, crawler.ErrScanInProgress) {
			h.updateStatus(chatID, statusMsg.MessageID, "Proses pemindaian atau pengiriman sedang berjalan di latar belakang. Coba lagi setelah selesai.")
			return
		}
		h.updateStatus(chatID, statusMsg.MessageID, fmt.Sprintf("Proses /applyall terhenti: %v", err))
		return
	}

	h.bot.Send(tgbotapi.NewDeleteMessage(chatID, statusMsg.MessageID))

	var sb strings.Builder
	sb.WriteString(fmt.Sprintf("APPLY ALL SELESAI\nTotal antrean email: %d\nBerhasil terkirim: %d\nDilewati (sudah pernah dilamar): %d\nGagal (tetap di antrean): %d",
		res.TotalQueued, len(res.Sent), res.SkippedDuplicate, len(res.Failed)))

	if len(res.Sent) > 0 {
		sb.WriteString("\n\nDaftar email terkirim:")
		for i, job := range res.Sent {
			sb.WriteString(fmt.Sprintf("\n%d. %s - %s (%s)", i+1, job.Position, job.Company, job.Email))
		}
	}
	if len(res.Failed) > 0 {
		sb.WriteString("\n\nGagal dikirim:")
		for i, fail := range res.Failed {
			sb.WriteString(fmt.Sprintf("\n%d. %s - %s (%s): %s", i+1, fail.Position, fail.Company, fail.Email, fail.Reason))
		}
	}

	h.bot.Send(tgbotapi.NewMessage(chatID, sb.String()))
}

func (h *Handler) showDigest(chatID int64) {
	emailJobs := h.store.GetEmailJobs()
	manualJobs := h.store.GetManualJobs()

	if len(emailJobs) == 0 && len(manualJobs) == 0 {
		h.bot.Send(tgbotapi.NewMessage(chatID, "Saat ini belum ada daftar lowongan baru di antrean. Ketik /scan untuk memindai."))
		return
	}

	summaryText := fmt.Sprintf("Rekap antrean lowongan kerja aktif saat ini:\n\n* Jalur Email Otomatis: %d lowongan\n* Jalur Portal / Link: %d lowongan\n\nBuka dashboard interaktif untuk mencari, memfilter, dan langsung mengirim lamaran tanpa membanjiri ruang obrolan:", len(emailJobs), len(manualJobs))

	msg := tgbotapi.NewMessage(chatID, summaryText)

	type webAppInfo struct {
		URL string `json:"url"`
	}
	type webAppButton struct {
		Text   string      `json:"text"`
		WebApp *webAppInfo `json:"web_app,omitempty"`
	}
	type webAppMarkup struct {
		InlineKeyboard [][]webAppButton `json:"inline_keyboard"`
	}

	msg.ReplyMarkup = webAppMarkup{
		InlineKeyboard: [][]webAppButton{
			{
				{
					Text:   "Buka Dashboard Lowongan",
					WebApp: &webAppInfo{URL: "https://jobber-bot.duckdns.org"},
				},
			},
		},
	}

	h.bot.Send(msg)
}

func (h *Handler) updateStatus(chatID int64, messageID int, newText string) {
	edit := tgbotapi.NewEditMessageText(chatID, messageID, newText)
	h.bot.Send(edit)
}
