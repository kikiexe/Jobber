package crawler

import (
	"strings"
	"testing"
)

func TestParseSerperJSON(t *testing.T) {
	jsonSample := []byte(`{
		"organic": [
			{
				"title": "Lowongan Golang Developer Jakarta",
				"link": "https://example.com/job/123",
				"snippet": "Dibutuhkan Golang Developer remote atau WFO Jakarta. Kirim CV ke career@example.com."
			}
		]
	}`)

	posts, err := ParseSerperJSON(jsonSample)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	if len(posts) != 1 {
		t.Fatalf("expected 1 post, got %d", len(posts))
	}

	p := posts[0]
	if !strings.HasPrefix(p.ID, "search:") {
		t.Errorf("expected ID prefix search:, got %s", p.ID)
	}
	if p.SourceURL != "https://example.com/job/123" {
		t.Errorf("expected source url https://example.com/job/123, got %s", p.SourceURL)
	}
	if !strings.Contains(p.Text, "Golang Developer") {
		t.Errorf("expected text to contain Golang Developer, got %s", p.Text)
	}
}

func TestParseJobRSS_ContentEncodedAndLinks(t *testing.T) {
	xmlSample := []byte(`<?xml version="1.0" encoding="utf-8"?>
<rss version="2.0" xmlns:content="http://purl.org/rss/1.0/modules/content/">
  <channel>
    <title>Portal Loker</title>
    <item>
      <title>PT Kopi Nusantara</title>
      <link>https://example.com/barista/456</link>
      <description>Ringkasan terpotong...</description>
      <content:encoded><![CDATA[<p>Dicari <b>Barista Full Time</b> penempatan Bandung.</p><p>Daftar melalui <a href="https://forms.gle/barista123">Formulir Online</a> atau email ke hrd@kopinusantara.id</p>]]></content:encoded>
    </item>
  </channel>
</rss>`)

	posts, err := ParseJobRSS(xmlSample, "Portal Disnakerja")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	if len(posts) != 1 {
		t.Fatalf("expected 1 post, got %d", len(posts))
	}

	p := posts[0]
	if !strings.HasPrefix(p.ID, "rss:") {
		t.Errorf("expected ID prefix rss:, got %s", p.ID)
	}
	if p.SourceName != "Portal Disnakerja" {
		t.Errorf("expected SourceName Portal Disnakerja, got %s", p.SourceName)
	}
	if !strings.Contains(p.Text, "hrd@kopinusantara.id") {
		t.Errorf("expected full content:encoded email to be extracted, got %s", p.Text)
	}
	if !strings.Contains(p.Text, "https://forms.gle/barista123") {
		t.Errorf("expected anchor href link to be extracted, got %s", p.Text)
	}
}
