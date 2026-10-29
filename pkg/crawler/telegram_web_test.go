package crawler

import (
	"strings"
	"testing"
)

func TestParseTelegramChannelHTML(t *testing.T) {
	htmlSample := `
<!DOCTYPE html>
<html>
<body>
  <div class="tgme_widget_message" data-post="lokerit/101">
    <div class="tgme_widget_message_photo_wrap" style="background-image:url('https://cdn.telegram.org/file/101.jpg')"></div>
    <div class="tgme_widget_message_text">
      Lowongan <b>Golang Backend Developer</b><br>
      Kualifikasi: Pengalaman 1 tahun Go, REST API.<br>
      Daftar di <a href="https://forms.gle/xyz123">Formulir Pendaftaran</a> atau kirim email ke hr@example.com.
    </div>
  </div>
  <div class="tgme_widget_message" data-post="lokerit/102">
    <div class="tgme_widget_message_photo_wrap" style="background-image:url('https://cdn.telegram.org/file/102.jpg')"></div>
  </div>
</body>
</html>
`
	posts, err := ParseTelegramChannelHTML(htmlSample, "lokerit")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	if len(posts) != 2 {
		t.Fatalf("expected 2 posts, got %d", len(posts))
	}

	first := posts[0]
	if first.ID != "tg:lokerit/101" {
		t.Errorf("expected ID tg:lokerit/101, got %s", first.ID)
	}
	if first.ImageURL != "https://cdn.telegram.org/file/101.jpg" {
		t.Errorf("expected image url, got %s", first.ImageURL)
	}
	if !strings.Contains(first.Text, "Formulir Pendaftaran (https://forms.gle/xyz123)") {
		t.Errorf("expected text to include extracted href, got %s", first.Text)
	}

	second := posts[1]
	if second.ID != "tg:lokerit/102" {
		t.Errorf("expected ID tg:lokerit/102, got %s", second.ID)
	}
	if second.ImageURL != "https://cdn.telegram.org/file/102.jpg" {
		t.Errorf("expected image url, got %s", second.ImageURL)
	}
}
