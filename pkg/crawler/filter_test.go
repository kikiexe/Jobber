package crawler

import (
	"testing"
	"time"

	"jobber/pkg/gemini"
)

func TestShouldInspectPost(t *testing.T) {
	tests := []struct {
		name     string
		post     RawPost
		expected bool
	}{
		{
			name: "Software engineer positive",
			post: RawPost{
				Text: "Dibutuhkan Backend Golang Developer di Jakarta. Kirim CV ke hrd@company.com",
			},
			expected: true,
		},
		{
			name: "Barista positive",
			post: RawPost{
				Text: "Lowongan Barista Coffee Shop shift pagi/malam Bandung.",
			},
			expected: true,
		},
		{
			name: "Negative job supir/driver",
			post: RawPost{
				Text: "Dibutuhkan supir pribadi SIM A untuk area Jakarta Barat.",
			},
			expected: false,
		},
		{
			name: "Negative job satpam/security",
			post: RawPost{
				Text: "Lowongan kerja satpam / security gedung perkantoran.",
			},
			expected: false,
		},
		{
			name: "Empty text with image URL (flyer)",
			post: RawPost{
				Text:     "",
				ImageURL: "https://example.com/poster.jpg",
			},
			expected: true,
		},
		{
			name: "Empty text without image",
			post: RawPost{
				Text:     "",
				ImageURL: "",
			},
			expected: false,
		},
		{
			name: "Web3 Solidity developer positive",
			post: RawPost{
				Text: "Hiring Smart Contract Developer (Solidity, Foundry) remote.",
			},
			expected: true,
		},
		{
			name: "Excluded DevOps engineer with server keyword",
			post: RawPost{
				Text:     "Lowongan DevOps Engineer untuk mengelola Linux Server dan CI/CD.",
				ImageURL: "https://example.com/devops.jpg",
			},
			expected: false,
		},
		{
			name: "Excluded AI Engineer",
			post: RawPost{
				Text:     "We are hiring AI Engineer & Machine Learning Specialist.",
				ImageURL: "https://example.com/ai.jpg",
			},
			expected: false,
		},
		{
			name: "Excluded Senior Product Manager with flyer",
			post: RawPost{
				Text:     "Lowongan kerja Senior Product Manager di perusahaan teknologi Jakarta.",
				ImageURL: "https://example.com/pm.jpg",
			},
			expected: false,
		},
		{
			name: "Excluded 3-5 years experience requirement",
			post: RawPost{
				Text:     "Azura Labs is Hiring\n1. Backend Engineer\nStack: Node.js, PostgreSQL\nPengalaman 3-5 Tahun",
				ImageURL: "https://example.com/azura.jpg",
			},
			expected: false,
		},
		{
			name: "Excluded Senior headline role",
			post: RawPost{
				Text: "Lowongan Senior Fullstack Developer (React & Laravel) Remote",
			},
			expected: false,
		},
		{
			name: "Excluded 2 years minimum experience",
			post: RawPost{
				Text: "Lowongan Fullstack Developer Laravel React. Minimal pengalaman 2 tahun di Jakarta.",
			},
			expected: false,
		},
		{
			name: "Excluded 2+ years English experience",
			post: RawPost{
				Text: "Hiring Backend Developer (Node.js) in Singapore. 2+ years of experience required.",
			},
			expected: false,
		},
		{
			name: "Excluded more than 1 year experience",
			post: RawPost{
				Text: "Dibutuhkan Frontend Developer React. Pengalaman lebih dari 1 tahun.",
			},
			expected: false,
		},
		{
			name: "Excluded Mid-Level headline role",
			post: RawPost{
				Text: "Mid-Level Backend Developer (Golang) Jakarta",
			},
			expected: false,
		},
		{
			name: "Allowed 1 year experience with age limit 28 tahun",
			post: RawPost{
				Text: "Lowongan Fullstack Developer Laravel React. Minimal pengalaman 1 tahun, usia maksimal 28 tahun.",
			},
			expected: true,
		},
		{
			name: "Excluded non-ASEAN location (UK/London)",
			post: RawPost{
				Text: "Hiring Junior Fullstack Developer (React & Node.js) in London, United Kingdom.",
			},
			expected: false,
		},
		{
			name: "Excluded non-ASEAN domain (.co.uk)",
			post: RawPost{
				Text: "Hiring Fullstack Developer. Send CV to contact@findyourtutor.co.uk",
			},
			expected: false,
		},
		{
			name: "Excluded onsite Singapore location",
			post: RawPost{
				Text: "Hiring Junior Backend Developer (Golang) in Singapore. Fresh graduate welcome.",
			},
			expected: false,
		},
		{
			name: "Allowed remote Singapore location",
			post: RawPost{
				Text: "Hiring Junior Fullstack Developer (React & Node.js) Remote Singapore.",
			},
			expected: true,
		},
		{
			name: "Allowed remote Malaysia location",
			post: RawPost{
				Text: "Hiring Junior Backend Developer (Laravel) Remote Malaysia.",
			},
			expected: true,
		},
		{
			name: "Excluded remote Singapore citizens only",
			post: RawPost{
				Text: "Hiring Junior Fullstack Developer Remote Singapore. Singaporean citizens only.",
			},
			expected: false,
		},
		{
			name: "Allowed Indonesia location (Yogyakarta)",
			post: RawPost{
				Text: "Lowongan Junior Backend Developer (Golang) di Yogyakarta. Fresh graduate welcome.",
			},
			expected: true,
		},
		{
			name: "Excluded stale post older than 14 days",
			post: RawPost{
				Text:        "Lowongan Junior Backend Golang Developer di Jakarta.",
				PublishedAt: time.Now().Add(-15 * 24 * time.Hour),
			},
			expected: false,
		},
		{
			name: "Allowed recent post within 14 days",
			post: RawPost{
				Text:        "Lowongan Junior Backend Golang Developer di Jakarta.",
				PublishedAt: time.Now().Add(-10 * 24 * time.Hour),
			},
			expected: true,
		},
		{
			name: "Allowed Junior role mentored by Senior Engineer",
			post: RawPost{
				Text: "Lowongan Fullstack Developer\nDibimbing langsung oleh Senior Engineer dan Tech Lead.",
			},
			expected: true,
		},
		{
			name: "Allowed multi-role post containing both Senior and Junior",
			post: RawPost{
				Text: "Hiring:\n1. Senior Backend Developer (Min. 4 tahun)\n2. Junior Frontend Developer (Min. 1 tahun)",
			},
			expected: true,
		},
		{
			name: "Excluded headline negative veto despite positive keyword",
			post: RawPost{
				Text: "Hiring DevOps Software Engineer (Docker, Kubernetes, Node.js) Jakarta",
			},
			expected: false,
		},
		{
			name: "Excluded remote US-only eligibility in body",
			post: RawPost{
				Text: "Hiring Junior Fullstack Developer (React, Go). Remote. Candidates must be authorized to work in the United States.",
			},
			expected: false,
		},
		{
			name: "Allowed multi-role post with generic headline containing DevOps and Fullstack",
			post: RawPost{
				Text: "PT Teknologi Nusantara is Hiring\n1. DevOps Engineer\n2. Junior Fullstack Developer (React & Laravel) Jakarta",
			},
			expected: true,
		},
		{
			name: "Excluded C# and ASP.NET Core stack",
			post: RawPost{
				Text: "Lowongan Fullstack Developer Jakarta. Menguasai C#, ASP.NET Core, React, dan PostgreSQL.",
			},
			expected: false,
		},
		{
			name: "Excluded Java Spring Boot stack",
			post: RawPost{
				Text: "Hiring Junior Backend Developer (Java, Spring Boot) Bandung.",
			},
			expected: false,
		},
		{
			name: "Allowed JavaScript stack (must not false-match Java)",
			post: RawPost{
				Text: "Lowongan Junior Fullstack Developer (JavaScript, TypeScript, React, Node.js) Jakarta.",
			},
			expected: true,
		},
		{
			name: "Allowed multi-role post mentioning Java alongside Laravel React",
			post: RawPost{
				Text: "PT Nusantara Tech Hiring\n1. Java Spring Developer\n2. Junior Fullstack Developer (Laravel & React) Jakarta",
			},
			expected: true,
		},
		{
			name: "Excluded general non-IT job with image and lowongan keyword",
			post: RawPost{
				Text:     "Informasi Lowongan Kerja Terbaru PT Bank Syariah Indonesia Tbk. Rincian posisi dapat diakses di tautan.",
				ImageURL: "https://example.com/bsi.jpg",
			},
			expected: false,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result := ShouldInspectPost(tt.post)
			if result != tt.expected {
				t.Errorf("ShouldInspectPost() = %v, expected %v", result, tt.expected)
			}
		})
	}
}

func TestShouldAdmitDiscoveredJob(t *testing.T) {
	blacklist := []string{"spam agency", "evilcorp.com"}

	tests := []struct {
		name           string
		job            *gemini.DiscoveredJob
		expectAdmitted bool
		expectReason   string
	}{
		{
			name: "Admits valid ASEAN junior job",
			job: &gemini.DiscoveredJob{
				IsJobAd:     true,
				IsRelevant:  true,
				Category:    "DEV",
				ApplyType:   gemini.ApplyTypeEmail,
				Company:     "PT Karya Digital",
				Position:    "Junior Fullstack Developer",
				Destination: "hr@karyadigital.id",
				Notes:       "Min 1 tahun, WFO Jakarta, Laravel & React",
			},
			expectAdmitted: true,
		},
		{
			name: "Rejects blacklisted company",
			job: &gemini.DiscoveredJob{
				IsJobAd:     true,
				IsRelevant:  true,
				Category:    "DEV",
				ApplyType:   gemini.ApplyTypeEmail,
				Company:     "PT Spam Agency Indonesia",
				Position:    "Backend Developer",
				Destination: "hr@agency.id",
				Notes:       "Jakarta",
			},
			expectAdmitted: false,
			expectReason:   "blacklisted",
		},
		{
			name: "Rejects AI false positive Senior title",
			job: &gemini.DiscoveredJob{
				IsJobAd:     true,
				IsRelevant:  true,
				Category:    "DEV",
				ApplyType:   gemini.ApplyTypeEmail,
				Company:     "PT Maju",
				Position:    "Senior Backend Engineer",
				Destination: "hr@maju.id",
				Notes:       "Jakarta",
			},
			expectAdmitted: false,
			expectReason:   "seniority_title",
		},
		{
			name: "Rejects AI false positive DevOps role",
			job: &gemini.DiscoveredJob{
				IsJobAd:     true,
				IsRelevant:  true,
				Category:    "DEV",
				ApplyType:   gemini.ApplyTypeEmail,
				Company:     "PT Maju",
				Position:    "DevOps Software Engineer",
				Destination: "hr@maju.id",
				Notes:       "Jakarta",
			},
			expectAdmitted: false,
			expectReason:   "excluded_role",
		},
		{
			name: "Rejects AI false positive > 1 year in notes",
			job: &gemini.DiscoveredJob{
				IsJobAd:     true,
				IsRelevant:  true,
				Category:    "DEV",
				ApplyType:   gemini.ApplyTypeEmail,
				Company:     "PT Maju",
				Position:    "Backend Developer",
				Destination: "hr@maju.id",
				Notes:       "Minimal pengalaman 2 tahun, WFO Bandung, Go & PostgreSQL",
			},
			expectAdmitted: false,
			expectReason:   "experience_gt_1y",
		},
		{
			name: "Rejects AI false positive UK domain",
			job: &gemini.DiscoveredJob{
				IsJobAd:     true,
				IsRelevant:  true,
				Category:    "DEV",
				ApplyType:   gemini.ApplyTypeEmail,
				Company:     "Find Your Tutor",
				Position:    "Fullstack Developer",
				Destination: "contact@findyourtutor.co.uk",
				Notes:       "Remote",
			},
			expectAdmitted: false,
			expectReason:   "non_indonesia_domain",
		},
		{
			name: "Rejects AI false positive C# / ASP.NET stack in notes",
			job: &gemini.DiscoveredJob{
				IsJobAd:     true,
				IsRelevant:  true,
				Category:    "DEV",
				ApplyType:   gemini.ApplyTypeEmail,
				Company:     "PT NMC",
				Position:    "Fullstack Developer",
				Destination: "hr@nmc.co.id",
				Notes:       "Menguasai C#, ASP.NET Core, React, dan PostgreSQL",
			},
			expectAdmitted: false,
			expectReason:   "excluded_stack",
		},
		{
			name: "Rejects AI false positive non-Indonesia location in notes",
			job: &gemini.DiscoveredJob{
				IsJobAd:     true,
				IsRelevant:  true,
				Category:    "DEV",
				ApplyType:   gemini.ApplyTypeLink,
				Company:     "EuroTech",
				Position:    "Frontend Developer",
				Destination: "https://eurotech.io/careers",
				Notes:       "Remote, EU residents only, React & TypeScript",
			},
			expectAdmitted: false,
			expectReason:   "non_indonesia_location",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			admitted, reason := ShouldAdmitDiscoveredJob(tt.job, blacklist)
			if admitted != tt.expectAdmitted {
				t.Errorf("ShouldAdmitDiscoveredJob() admitted=%v (reason=%q), expected %v", admitted, reason, tt.expectAdmitted)
			}
			if !tt.expectAdmitted && reason != tt.expectReason {
				t.Errorf("ShouldAdmitDiscoveredJob() reason=%q, expected %q", reason, tt.expectReason)
			}
		})
	}
}
