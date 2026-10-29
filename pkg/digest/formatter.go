package digest

import (
	"fmt"
	"strings"
	"unicode/utf8"
)

const (
	MaxTelegramMessageRunes = 3800
)

// FormatDailyDigest formats queued jobs into two clean sections: Email Apply and Manual Apply.
func FormatDailyDigest(emailJobs []QueuedJob, manualJobs []QueuedJob) string {
	var sb strings.Builder

	sb.WriteString("=== REKAP LOWONGAN KERJA HARIAN ===\n")
	sb.WriteString("Berikut adalah lowongan kerja terkurasi untuk profil Anda:\n\n")

	// SECTION 1: EMAIL JOBS
	sb.WriteString("=== BAGIAN 1: BISA LANGSUNG KIRIM EMAIL (OTOMATIS) ===\n")
	if len(emailJobs) == 0 {
		sb.WriteString("Tidak ada lowongan baru dengan jalur email hari ini.\n\n")
	} else {
		for i, job := range emailJobs {
			catLabel := "DEV"
			if strings.EqualFold(job.Category, "FNB") {
				catLabel = "FNB"
			}
			sb.WriteString(fmt.Sprintf("%d. [%s] %s di %s\n", i+1, catLabel, job.Position, job.Company))
			sb.WriteString(fmt.Sprintf("   Sumber: %s\n", job.SourceName))
			sb.WriteString(fmt.Sprintf("   Email Tujuan: %s\n", job.Destination))
			if strings.TrimSpace(job.Notes) != "" {
				sb.WriteString(fmt.Sprintf("   Catatan: %s\n", job.Notes))
			}
			sb.WriteString(fmt.Sprintf("   Kirim Lamaran: /apply_%d\n\n", i+1))
		}
	}

	// SECTION 2: MANUAL JOBS
	sb.WriteString("=== BAGIAN 2: ISI FORM / SCAN QR / PORTAL JOB (MANUAL) ===\n")
	if len(manualJobs) == 0 {
		sb.WriteString("Tidak ada lowongan form/portal baru hari ini.\n\n")
	} else {
		for i, job := range manualJobs {
			catLabel := "DEV"
			if strings.EqualFold(job.Category, "FNB") {
				catLabel = "FNB"
			}
			sb.WriteString(fmt.Sprintf("%d. [%s] %s di %s\n", i+1, catLabel, job.Position, job.Company))
			sb.WriteString(fmt.Sprintf("   Sumber: %s\n", job.SourceName))
			sb.WriteString(fmt.Sprintf("   Link Pendaftaran: %s\n", job.Destination))
			if strings.TrimSpace(job.Notes) != "" {
				sb.WriteString(fmt.Sprintf("   Catatan: %s\n", job.Notes))
			}
			sb.WriteString("\n")
		}
	}

	// Footer instructions
	sb.WriteString("========================================\n")
	sb.WriteString("Ketik /scan untuk memindai ulang sumber sekarang.\n")
	sb.WriteString("Ketik /dismiss untuk membersihkan antrean saat ini.")

	return sb.String()
}

// SplitTelegramMessages splits a long text into chunks of at most maxRunes, breaking on newlines.
func SplitTelegramMessages(text string, maxRunes int) []string {
	if maxRunes <= 0 {
		maxRunes = MaxTelegramMessageRunes
	}

	if utf8.RuneCountInString(text) <= maxRunes {
		return []string{text}
	}

	lines := strings.Split(text, "\n")
	var chunks []string
	var currentChunk strings.Builder
	currentRuneCount := 0

	for _, line := range lines {
		lineRuneCount := utf8.RuneCountInString(line) + 1 // +1 for the newline

		if currentRuneCount+lineRuneCount > maxRunes && currentRuneCount > 0 {
			chunks = append(chunks, strings.TrimRight(currentChunk.String(), "\n"))
			currentChunk.Reset()
			currentRuneCount = 0
		}

		// If a single line itself exceeds maxRunes, slice it hard
		if lineRuneCount > maxRunes {
			runes := []rune(line)
			for len(runes) > 0 {
				n := maxRunes
				if len(runes) < n {
					n = len(runes)
				}
				chunks = append(chunks, string(runes[:n]))
				runes = runes[n:]
			}
			continue
		}

		currentChunk.WriteString(line)
		currentChunk.WriteString("\n")
		currentRuneCount += lineRuneCount
	}

	if currentChunk.Len() > 0 {
		remaining := strings.TrimRight(currentChunk.String(), "\n")
		if remaining != "" {
			chunks = append(chunks, remaining)
		}
	}

	return chunks
}
