package digest

import (
	"strings"
	"testing"
	"unicode/utf8"
)

func TestFormatDailyDigest(t *testing.T) {
	emails := []QueuedJob{
		{
			ID:          "1",
			Category:    "DEV",
			Company:     "Tech Co",
			Position:    "Go Developer",
			Destination: "jobs@tech.com",
			SourceName:  "Telegram @lokerit",
			Notes:       "Remote WFH",
		},
	}

	manuals := []QueuedJob{
		{
			ID:          "2",
			Category:    "FNB",
			Company:     "Cafe Kopi",
			Position:    "Barista",
			Destination: "https://forms.gle/test",
			SourceName:  "Search (Bing)",
			Notes:       "Bandung",
		},
	}

	formatted := FormatDailyDigest(emails, manuals)

	if !strings.Contains(formatted, "BAGIAN 1: BISA LANGSUNG KIRIM EMAIL") {
		t.Errorf("missing section 1 header")
	}
	if !strings.Contains(formatted, "/apply_1") {
		t.Errorf("missing /apply_1 command")
	}
	if !strings.Contains(formatted, "BAGIAN 2: ISI FORM / SCAN QR / PORTAL JOB") {
		t.Errorf("missing section 2 header")
	}
	if !strings.Contains(formatted, "https://forms.gle/test") {
		t.Errorf("missing registration link")
	}
}

func TestSplitTelegramMessages(t *testing.T) {
	shortText := "Line 1\nLine 2\nLine 3"
	chunks := SplitTelegramMessages(shortText, 100)
	if len(chunks) != 1 || chunks[0] != shortText {
		t.Errorf("expected 1 chunk, got %d", len(chunks))
	}

	longLine := strings.Repeat("A", 50)
	textWithManyLines := strings.Join([]string{longLine, longLine, longLine}, "\n")
	chunks = SplitTelegramMessages(textWithManyLines, 70)
	if len(chunks) < 2 {
		t.Errorf("expected at least 2 chunks, got %d", len(chunks))
	}
	for i, c := range chunks {
		if utf8.RuneCountInString(c) > 70 {
			t.Errorf("chunk %d exceeds max runes 70: %d", i, utf8.RuneCountInString(c))
		}
	}
}
