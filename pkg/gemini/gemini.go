package gemini

import (
	"context"
	"encoding/json"
	"fmt"
	"log"
	"math"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"time"

	"google.golang.org/genai"
)

const (
	deprecatedModelCooldown = 24 * time.Hour
	defaultDailyCooldown    = 2 * time.Hour
	defaultMinuteCooldown   = 35 * time.Second
	maxWaitForShortCooldown = 65 * time.Second
)

var retryInRegex = regexp.MustCompile(`(?i)retry in ([0-9hms.]+)`)

type ApplyType string

const (
	ApplyTypeEmail ApplyType = "EMAIL"
	ApplyTypeLink  ApplyType = "LINK"
	ApplyTypeNone  ApplyType = "NONE"
)

type JobDetails struct {
	Category   string `json:"category"`
	Company    string `json:"company"`
	Position   string `json:"position"`
	Email      string `json:"email"`
	Subject    string `json:"subject"`
	EmailDraft string `json:"email_draft"`
}

type DiscoveredJob struct {
	IsJobAd     bool      `json:"is_job_ad"`
	IsRelevant  bool      `json:"is_relevant"`
	Category    string    `json:"category"`
	ApplyType   ApplyType `json:"apply_type"`
	Company     string    `json:"company"`
	Position    string    `json:"position"`
	Destination string    `json:"destination"`
	SubjectHint string    `json:"subject_hint"`
	Notes       string    `json:"notes"`
}

type ApplicationDraft struct {
	Subject    string `json:"subject"`
	EmailDraft string `json:"email_draft"`
}

type Service struct {
	client        *genai.Client
	models        []string
	cooldownMu    sync.Mutex
	cooldownUntil map[string]time.Time
}

// NewService creates a new Gemini service wrapper client.
func NewService(ctx context.Context, apiKey string, configuredModel string) (*Service, error) {
	client, err := genai.NewClient(ctx, &genai.ClientConfig{
		APIKey:  apiKey,
		Backend: genai.BackendGeminiAPI,
	})
	if err != nil {
		return nil, fmt.Errorf("failed to create gemini client: %w", err)
	}

	defaultModels := []string{
		"gemini-3.8-flash",
		"gemini-3.7-flash",
		"gemini-3.6-flash",
		"gemini-3.5-flash",
		"gemini-3.5-flash-lite",
		"gemini-3.1-flash-lite",
	}

	var models []string
	if strings.TrimSpace(configuredModel) != "" {
		for _, m := range strings.Split(configuredModel, ",") {
			trimmed := strings.TrimSpace(m)
			if trimmed != "" {
				models = append(models, trimmed)
			}
		}
	}

	for _, dm := range defaultModels {
		exists := false
		for _, m := range models {
			if strings.EqualFold(m, dm) {
				exists = true
				break
			}
		}
		if !exists {
			models = append(models, dm)
		}
	}

	return &Service{
		client:        client,
		models:        models,
		cooldownUntil: make(map[string]time.Time),
	}, nil
}

func (s *Service) isModelCoolingDown(modelName string, now time.Time) (bool, time.Duration) {
	s.cooldownMu.Lock()
	defer s.cooldownMu.Unlock()

	until, exists := s.cooldownUntil[modelName]
	if !exists || !until.After(now) {
		delete(s.cooldownUntil, modelName)
		return false, 0
	}
	return true, until.Sub(now)
}

func (s *Service) setModelCooldown(modelName string, d time.Duration) {
	if d <= 0 {
		return
	}
	s.cooldownMu.Lock()
	s.cooldownUntil[modelName] = time.Now().Add(d)
	s.cooldownMu.Unlock()
}

func (s *Service) shortestRemainingCooldown(now time.Time) time.Duration {
	s.cooldownMu.Lock()
	defer s.cooldownMu.Unlock()

	var shortest time.Duration
	for _, modelName := range s.models {
		until, exists := s.cooldownUntil[modelName]
		if !exists || !until.After(now) {
			return 0
		}
		rem := until.Sub(now)
		if shortest == 0 || rem < shortest {
			shortest = rem
		}
	}
	return shortest
}

// classifyGeminiError determines whether retrying the same model immediately is futile
// and returns an appropriate Free Tier cooldown duration for that specific model.
func classifyGeminiError(err error) (skipImmediateRetry bool, cooldown time.Duration) {
	if err == nil {
		return false, 0
	}
	msg := err.Error()
	lower := strings.ToLower(msg)

	if strings.Contains(lower, "error 404") || strings.Contains(lower, "not_found") || strings.Contains(lower, "no longer available") {
		return true, deprecatedModelCooldown
	}

	if strings.Contains(lower, "generaterequestsperday") || strings.Contains(lower, "per day limit exceeded") {
		return true, parseRetryDelay(msg, defaultDailyCooldown)
	}

	if strings.Contains(lower, "error 429") || strings.Contains(lower, "resource_exhausted") || strings.Contains(lower, "generaterequestsperminute") {
		return true, parseRetryDelay(msg, defaultMinuteCooldown)
	}

	return false, 0
}

func isTransientOverloadError(err error) bool {
	if err == nil {
		return false
	}
	lower := strings.ToLower(err.Error())
	return strings.Contains(lower, "error 503") || strings.Contains(lower, "status: unavailable") || strings.Contains(lower, "high demand")
}

func parseRetryDelay(errMsg string, fallback time.Duration) time.Duration {
	matches := retryInRegex.FindStringSubmatch(errMsg)
	if len(matches) < 2 {
		return fallback
	}
	cleaned := strings.TrimRight(matches[1], ".")
	parsed, err := time.ParseDuration(cleaned)
	if err != nil || parsed <= 0 {
		return fallback
	}
	return parsed + time.Second
}

// generateJSON executes Free Tier aware model rotation, cooldown skipping, exponential backoff retry, and JSON unmarshaling.
func (s *Service) generateJSON(ctx context.Context, parts []*genai.Part, schema *genai.Schema, dest any) error {
	config := &genai.GenerateContentConfig{
		ResponseMIMEType: "application/json",
		ResponseSchema:   schema,
	}

	// Allow one wait cycle if all models are temporarily in short per-minute RPM cooldown
	for pass := 0; pass < 2; pass++ {
		var resp *genai.GenerateContentResponse
		var lastErr error
		triedAny := false

		for _, modelName := range s.models {
			if cooling, rem := s.isModelCoolingDown(modelName, time.Now()); cooling {
				log.Printf("Skipping model %s (cooldown remaining: %v)", modelName, rem.Round(time.Second))
				continue
			}

			triedAny = true
			maxAttempts := 2
			for attempt := 1; attempt <= maxAttempts; attempt++ {
				resp, lastErr = s.client.Models.GenerateContent(
					ctx,
					modelName,
					[]*genai.Content{{Parts: parts}},
					config,
				)
				if lastErr == nil {
					log.Printf("Successfully generated content using model: %s", modelName)
					rawText := resp.Text()
					if err := json.Unmarshal([]byte(rawText), dest); err != nil {
						return fmt.Errorf("failed to unmarshal JSON response: %w. Response text: %s", err, rawText)
					}
					return nil
				}

				log.Printf("Model %s failed (attempt %d/%d): %v", modelName, attempt, maxAttempts, lastErr)

				skipRetry, cooldown := classifyGeminiError(lastErr)
				if cooldown > 0 {
					s.setModelCooldown(modelName, cooldown)
					log.Printf("Marked model %s on cooldown for %v", modelName, cooldown.Round(time.Second))
				}
				if skipRetry {
					break
				}

				if attempt < maxAttempts {
					delay := time.Duration(math.Pow(2, float64(attempt))) * time.Second
					select {
					case <-ctx.Done():
						return ctx.Err()
					case <-time.After(delay):
					}
				} else if isTransientOverloadError(lastErr) {
					s.setModelCooldown(modelName, defaultMinuteCooldown)
					log.Printf("Model %s remained overloaded after %d attempts; cooling down for %v", modelName, maxAttempts, defaultMinuteCooldown)
				}
			}

			log.Printf("Switching from model %s to next available fallback model", modelName)
		}

		// If every model is currently in a short per-minute RPM cooldown, wait once for the earliest model to recover
		shortest := s.shortestRemainingCooldown(time.Now())
		if pass == 0 && shortest > 0 && shortest <= maxWaitForShortCooldown {
			log.Printf("All candidate models are in temporary RPM cooldown; waiting %v for earliest model recovery", shortest.Round(time.Second))
			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-time.After(shortest):
				continue
			}
		}

		if !triedAny && lastErr == nil {
			return fmt.Errorf("all candidate Gemini models (%s) have exhausted their quota; next recovery in %v", strings.Join(s.models, ", "), shortest.Round(time.Minute))
		}
		return fmt.Errorf("failed to generate content across candidate models (%s): %w", strings.Join(s.models, ", "), lastErr)
	}

	return fmt.Errorf("failed to generate content across all candidate models (%s)", strings.Join(s.models, ", "))
}

// buildCoverLetterInstruction returns the unified prompt template for drafting cover letters.
func buildCoverLetterInstruction(cvDevSummary, cvFnBSummary string) string {
	return fmt.Sprintf(`Berdasarkan kategori pekerjaan yang ditentukan (DEV atau FNB), pilih salah satu data CV pelamar berikut:

=== Data CV Developer ===
%s
=========================

=== Data CV FnB/Barista ===
%s
===========================

Draf email WAJIB mengikuti format template berikut ini secara presisi, dengan mengganti semua placeholder bertanda [] menggunakan informasi yang sesuai dari data CV yang terpilih dan informasi lowongan:

Dengan hormat,

Sehubungan dengan lowongan posisi [Nama Posisi] yang saya temukan, saya tertarik untuk mengajukan lamaran. Dengan latar belakang [Pendidikan/Pengalaman Terakhir Anda] dan pengalaman selama [Jumlah waktu/bulan/tahun] di bidang [Bidang/Keahlian], saya pernah [Capaian/Pekerjaan 1 dari CV] serta [Capaian/Pekerjaan 2 dari CV].

Keterampilan saya dalam [Keterampilan 1], [Keterampilan 2], dan [Keterampilan 3] sangat relevan dengan persyaratan yang tercantum dalam deskripsi pekerjaan. Saya yakin dapat memberikan kontribusi yang signifikan dalam [Area spesifik pekerjaan/Tujuan lowongan].

Terlampir saya sertakan CV dan portofolio yang lebih lengkap untuk dipertimbangkan. Saya sangat berminat untuk berdiskusi lebih lanjut mengenai peluang ini.

Terima kasih atas perhatiannya.

Hormat saya,
[Nama Lengkap Pelamar]
[Alamat Email Pelamar]
No. HP/WhatsApp: 081215536136

Ketentuan Tambahan:
- Subjek email (subject) wajib menggunakan subjek khusus yang diminta/tertulis di dalam informasi lowongan (misalnya "Kitchen_peachy"). Jika tidak ada instruksi subjek khusus, gunakan format: "Berkas Lamaran - [Nama Lengkap Pelamar] - [Nama Posisi]"
- Draf email wajib menggunakan baris kosong (double newline) untuk memisahkan setiap paragraf agar terlihat rapi dan terstruktur.
- Jangan menggunakan kata-kata overclaim atau berlebihan seperti "profesional", "professional", "ahli", "expert", dll. Tuliskan peran atau latar belakang secara jujur dan apa adanya sesuai dengan riwayat pada CV.
- Jangan sertakan placeholder kosong atau teks tanda kurung siku [] dalam draf akhir. Semua harus terisi menggunakan data nyata.`, cvDevSummary, cvFnBSummary)
}

// ExtractJobDetails extracts relevant info from the job ad image and generates an email draft using CV details.
func (s *Service) ExtractJobDetails(ctx context.Context, imageBytes []byte, mimeType string, cvDevSummary string, cvFnBSummary string) (*JobDetails, error) {
	schema := &genai.Schema{
		Type: genai.TypeObject,
		Properties: map[string]*genai.Schema{
			"category":    {Type: genai.TypeString, Enum: []string{"DEV", "FNB"}, Description: "Kategori pekerjaan. DEV untuk IT/software developer, FNB untuk barista/cafe/kitchen/food & beverage."},
			"company":     {Type: genai.TypeString, Description: "Nama perusahaan"},
			"position":    {Type: genai.TypeString, Description: "Posisi pekerjaan yang dilamar"},
			"email":       {Type: genai.TypeString, Description: "Alamat email penerima lowongan yang tertulis eksplisit di gambar (periksa ejaan setiap huruf domain dan TLD dengan sangat teliti, jangan mengarang jika tidak terbaca jelas)"},
			"subject":     {Type: genai.TypeString, Description: "Subjek email lamaran yang profesional"},
			"email_draft": {Type: genai.TypeString, Description: "Draft email lamaran / cover letter dalam bahasa Indonesia yang disesuaikan dengan deskripsi pekerjaan pada gambar lowongan dan CV pelamar."},
		},
		Required: []string{"category", "company", "position", "email", "subject", "email_draft"},
	}

	instruction := buildCoverLetterInstruction(cvDevSummary, cvFnBSummary)
	prompt := fmt.Sprintf("Menganalisis gambar lowongan kerja ini. Tentukan apakah ini kategori DEV atau FNB.\n%s", instruction)

	parts := []*genai.Part{
		{Text: prompt},
		{InlineData: &genai.Blob{
			Data:     imageBytes,
			MIMEType: mimeType,
		}},
	}

	var details JobDetails
	if err := s.generateJSON(ctx, parts, schema, &details); err != nil {
		return nil, err
	}

	return &details, nil
}

// AnalyzeDiscoveredPost analyzes crawled post content (text and optional image) to extract job metadata without generating cover letter.
func (s *Service) AnalyzeDiscoveredPost(ctx context.Context, captionText string, sourceURL string, imageBytes []byte, mimeType string) (*DiscoveredJob, error) {
	schema := &genai.Schema{
		Type: genai.TypeObject,
		Properties: map[string]*genai.Schema{
			"is_job_ad":    {Type: genai.TypeBoolean, Description: "True jika konten benar-benar pengumuman lowongan kerja aktif yang belum melewati batas waktu pendaftaran (bukan tips karir, meme, berita, promosi kursus/bootcamp, atau loker kadaluarsa)."},
			"is_relevant":  {Type: genai.TypeBoolean, Description: "True HANYA jika posisi masuk target (Fullstack/Frontend/Backend/Web/Web3 Developer atau Barista/Kitchen/Crew Cafe), level pengalaman <= 1 tahun (Fresh Grad, Junior, maks 1 tahun, atau tanpa minimal tahun), DAN berlokasi di Indonesia (semua sistem kerja) ATAU Remote di Singapura/Malaysia. False untuk Mid-Level/Senior/Lead/Manager, syarat > 1 tahun (>= 2 tahun), WFO/Hybrid Singapura/Malaysia, negara lain, atau posisi/stack non-target."},
			"category":     {Type: genai.TypeString, Enum: []string{"DEV", "FNB"}, Description: "Kategori lowongan: DEV atau FNB."},
			"apply_type":   {Type: genai.TypeString, Enum: []string{"EMAIL", "LINK", "NONE"}, Description: "EMAIL jika ada alamat email tujuan lamaran. LINK jika pendaftaran via tautan form/portal/QR. NONE jika hanya WhatsApp/tidak jelas."},
			"company":      {Type: genai.TypeString, Description: "Nama perusahaan atau tempat usaha yang membuka lowongan."},
			"position":     {Type: genai.TypeString, Description: "Nama posisi pekerjaan yang masuk target (tanpa menyertakan posisi lain yang tidak relevan)."},
			"destination":  {Type: genai.TypeString, Description: "Alamat email nyata dan lengkap yang tertulis eksplisit di iklan jika EMAIL, atau URL form/pendaftaran jika LINK. DILARANG mengarang email contoh/placeholder atau mengambil email yang terpotong titik-titik."},
			"subject_hint": {Type: genai.TypeString, Description: "Instruksi format subjek email khusus jika diminta di dalam iklan (kosongkan jika tidak ada)."},
			"notes":        {Type: genai.TypeString, Description: "Ringkasan singkat 1 kalimat mencakup lokasi, sistem kerja (WFO/Remote), atau kualifikasi utama."},
		},
		Required: []string{"is_job_ad", "is_relevant", "category", "apply_type", "company", "position", "destination", "notes"},
	}

	today := time.Now().Format("2006-01-02")
	prompt := fmt.Sprintf(`Analisis konten postingan berikut secara cermat:

Tanggal Hari Ini: %s
Source URL: %s
Post Content:
%s

Aturan Ekstraksi:
1. is_job_ad: Set true hanya jika ini adalah pengumuman lowongan kerja aktif. WAJIB set false jika tanggal deadline/penutupan lamaran yang tertulis di teks atau poster sudah lewat dari Tanggal Hari Ini.
2. is_relevant: Set true HANYA jika memenuhi KETIGA syarat (Bidang & Stack Target, Batas Pengalaman <= 1 Tahun, DAN Wilayah Indonesia) berikut:
   A. Bidang Target & Stack Keahlian:
      - Target DEV (Utama): Fullstack Developer, Frontend Developer, Backend Developer, Web Developer, Software Engineer (fokus Web/Backend/Fullstack), atau Web3 / Blockchain / Smart Contract Developer dengan stack: PHP/Laravel, TypeScript/JavaScript, Svelte, React, Next.js, Node.js, Python/FastAPI, Golang, Solidity/Foundry.
      - Target FNB (Opsional): Barista, Kitchen Staff / Cook Helper, atau Crew Cafe / Kedai Kopi.
      - WAJIB set is_relevant = false untuk posisi di luar daftar tersebut: DevOps/SRE/Cloud/Infra/SysAdmin, AI/ML Engineer, Data Scientist/Analyst/Engineer, Product/Project Manager, Business Analyst, Mobile Developer murni (Android/iOS/Flutter), QA/Tester, UI/UX Designer, IT Support, serta Marketing/Sales (termasuk posisi campuran seperti Web Development & Marketing).
      - WAJIB set is_relevant = false jika lowongan mensyaratkan bahasa/framework di luar keahlian pelamar seperti: C#, .NET, ASP.NET, Blazor, Java, Spring Boot, Ruby on Rails, SAP/ABAP, Salesforce, Odoo, C++, Swift, Objective-C, Delphi, COBOL.
   B. Batas Senioritas & Tahun Pengalaman (Maksimal 1 Tahun):
      - TERIMA jika lowongan untuk Fresh Graduate, Entry Level, Junior, Associate, Intern, syarat pengalaman maksimal 1 tahun (contoh: 0-1 tahun, min 1 tahun, 1 year), ATAU tidak mencantumkan syarat minimal tahun pengalaman sama sekali (selama bukan level Mid-Level/Senior/Lead).
      - WAJIB TOLAK (set is_relevant = false) jika nama posisi mengandung level Mid-Level, Middle, Senior, Sr., Tech Lead, Team Lead, Principal, Staff Engineer, Architect, Head, VP, atau Manager.
      - WAJIB TOLAK (set is_relevant = false) jika kualifikasi mewajibkan pengalaman lebih dari 1 tahun (contoh: min. 2 tahun, 2+ tahun, 2-3 tahun, 3-5 tahun, 2 years experience, > 1 tahun, lebih dari 1 tahun).
   C. Batas Wilayah (Indonesia + Remote Singapura/Malaysia):
      - TERIMA semua lowongan yang berlokasi atau menargetkan kandidat di Indonesia (WFO, Hybrid, maupun Remote Indonesia).
      - TERIMA lowongan Singapura atau Malaysia HANYA jika bersifat Remote (WFH) dan tidak mewajibkan warga negara/PR/domisili lokal.
      - WAJIB TOLAK (set is_relevant = false) jika lowongan WFO/Onsite/Hybrid di Singapura/Malaysia, atau berlokasi/menargetkan negara lain (Thailand, Vietnam, Filipina, US, UK, Eropa/EU/EMEA, Australia, Kanada, India, Jepang, Korea, China, Dubai/UAE, atau domain luar seperti .co.uk, .com.au).
   D. Pengumuman Multi-Posisi:
      - Jika satu pengumuman membuka beberapa posisi sekaligus, ekstrak HANYA posisi yang lolos syarat A, B, DAN C pada field position. Jika tidak ada satu pun yang memenuhi ketiganya, set is_relevant = false.
3. category: "DEV" atau "FNB".
4. apply_type & destination:
   - Set apply_type = "EMAIL" HANYA jika iklan secara eksplisit menampilkan alamat email nyata yang LENGKAP (memiliki @ dan domain lengkap dengan TLD). Periksa ejaan setiap huruf nama domain dan TLD (.com, .co.id, .id, dll) secara persis sesuai teks/gambar. DILARANG KERAS mengarang/menebak email dari nama perusahaan (seperti hrd@namaperusahaan.co.id), mengarang email placeholder (company.com, example.com), atau mengambil email yang terpotong tanda "..." atau tanpa TLD.
   - Jika ada email lengkap DAN link form/website, prioritaskan "EMAIL".
   - Jika tidak ada email yang lengkap dan valid namun mencantumkan URL pendaftaran (Google Form, link web, bit.ly, tautan karir, atau URL yang ada di teks/poster), set apply_type = "LINK" dan destination = URL pendaftaran tersebut. Jika form langsung di halaman sumber, gunakan Source URL.
   - Jika hanya menyertakan nomor WhatsApp atau tidak ada email/tautan yang jelas, set apply_type = "NONE" dan destination = "".
5. company & position: Ekstrak nama perusahaan dan nama posisi secara ringkas dan tepat.
6. subject_hint: Tulis instruksi subjek khusus jika tertulis di postingan/poster (misalnya "Posisi - Nama"). Jika tidak ada, kosongkan.
7. notes: Tulis ringkasan padat 1-2 kalimat yang jelas (tanpa titik-titik terpotong) mencakup stack/teknologi utama, syarat pengalaman (atau "Tanpa minimal tahun"), lokasi & sistem kerja (WFO/Hybrid/Remote), serta tanggung jawab/kualifikasi inti.`, today, sourceURL, captionText)

	parts := []*genai.Part{
		{Text: prompt},
	}
	if len(imageBytes) > 0 {
		if mimeType == "" {
			mimeType = "image/jpeg"
		}
		parts = append(parts, &genai.Part{
			InlineData: &genai.Blob{
				Data:     imageBytes,
				MIMEType: mimeType,
			},
		})
	}

	var result DiscoveredJob
	if err := s.generateJSON(ctx, parts, schema, &result); err != nil {
		return nil, err
	}

	return &result, nil
}

// GenerateApplicationDraft generates a tailored subject and email draft for a specific queued job.
func (s *Service) GenerateApplicationDraft(ctx context.Context, category, company, position, subjectHint, notes, rawText, cvDevSummary, cvFnBSummary string) (*ApplicationDraft, error) {
	schema := &genai.Schema{
		Type: genai.TypeObject,
		Properties: map[string]*genai.Schema{
			"subject":     {Type: genai.TypeString, Description: "Subjek email lamaran kerja"},
			"email_draft": {Type: genai.TypeString, Description: "Draft email lamaran / cover letter lengkap sesuai format"},
		},
		Required: []string{"subject", "email_draft"},
	}

	cvInstruction := buildCoverLetterInstruction(cvDevSummary, cvFnBSummary)
	prompt := fmt.Sprintf(`Buatkan subjek dan draf email lamaran kerja untuk posisi berikut:

Kategori: %s
Perusahaan: %s
Posisi: %s
Instruksi Subjek Tertulis: %s
Catatan Tambahan: %s
Teks Asli Lowongan:
%s

%s`, category, company, position, subjectHint, notes, rawText, cvInstruction)

	parts := []*genai.Part{
		{Text: prompt},
	}

	var draft ApplicationDraft
	if err := s.generateJSON(ctx, parts, schema, &draft); err != nil {
		return nil, err
	}

	return &draft, nil
}

func detectMIMEType(path string) string {
	ext := strings.ToLower(filepath.Ext(path))
	switch ext {
	case ".jpg", ".jpeg":
		return "image/jpeg"
	case ".png":
		return "image/png"
	case ".webp":
		return "image/webp"
	default:
		return ""
	}
}
