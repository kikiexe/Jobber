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
      <pubDate>Wed, 01 Apr 2026 08:00:00 +0700</pubDate>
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
	if p.PublishedAt.IsZero() || p.PublishedAt.Year() != 2026 || p.PublishedAt.Month() != 4 {
		t.Errorf("expected parsed PublishedAt from pubDate, got %v", p.PublishedAt)
	}
}

func TestParseInstagramEmbedHTML(t *testing.T) {
	sample := `<div class="Embed"><img class="EmbeddedMediaImage" src="https://scontent.cdninstagram.com/poster123.jpg" /><div class="Caption"><a class="CaptionUsername">loker_it</a><br /><br />Dibutuhkan Fullstack Developer (React &amp; Laravel)<br />Kirim CV ke hrd&#064;tech.id<div class="CaptionComments">komentar netizen</div></div></div>`

	caption, imgURL := ParseInstagramEmbedHTML(sample)
	if imgURL != "https://scontent.cdninstagram.com/poster123.jpg" {
		t.Errorf("expected poster image URL, got %s", imgURL)
	}
	if !strings.Contains(caption, "hrd@tech.id") {
		t.Errorf("expected decoded email hrd@tech.id in caption, got %s", caption)
	}
	if strings.Contains(caption, "komentar netizen") {
		t.Errorf("expected CaptionComments to be excluded, got %s", caption)
	}
}

func TestExtractWebPageText(t *testing.T) {
	sample := `<!DOCTYPE html><html><body>
		<header><nav>Home | About | Login</nav></header>
		<article>
			<h1>Lowongan Full Stack Developer</h1>
			<p>RS Meilia Cibubur membuka lowongan Full Stack Developer untuk kandidat pengalaman 1 tahun.</p>
			<ul><li>Menguasai PHP, Laravel, JavaScript, dan MySQL</li><li>Kirim CV ke hrd@yakesma.org dengan subjek Nama - Staff IT Dev</li></ul>
		</article>
		<script>console.log("ignore me");</script>
		<footer>Copyright 2026</footer>
	</body></html>`

	got := ExtractWebPageText(sample)
	if !strings.Contains(got, "hrd@yakesma.org") || !strings.Contains(got, "Laravel") {
		t.Errorf("expected article job text extracted, got: %s", got)
	}
	if strings.Contains(got, "Copyright 2026") || strings.Contains(got, "ignore me") || strings.Contains(got, "Home | About") {
		t.Errorf("expected nav/script/footer stripped, got: %s", got)
	}
}

func TestBuildPortalRSSFeedTargets_SkipsMultiWordGooglePhrases(t *testing.T) {
	targets := buildPortalRSSFeedTargets([]string{
		"lowongan fullstack developer indonesia kirim cv email",
		"site:instagram.com/hiresflow",
	})
	if len(targets) == 0 {
		t.Fatal("expected fallback to defaultPortalRSSKeywords + main feeds")
	}
	for _, target := range targets {
		if strings.Contains(target.url, "kirim+cv") || strings.Contains(target.url, "instagram.com") {
			t.Errorf("multi-word/dork query leaked into portal RSS target: %s", target.url)
		}
	}

	hasMainDisnakerja := false
	hasDeveloper := false
	for _, target := range targets {
		if target.url == "https://www.disnakerja.com/feed/" {
			hasMainDisnakerja = true
		}
		if strings.Contains(target.url, "s=developer") {
			hasDeveloper = true
		}
	}
	if !hasMainDisnakerja || !hasDeveloper {
		t.Errorf("expected main feed and default keyword targets, got %+v", targets)
	}
}
