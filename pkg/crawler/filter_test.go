package crawler

import (
	"testing"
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
			name: "Allowed 1-2 years experience with age limit 28 tahun",
			post: RawPost{
				Text: "Lowongan Fullstack Developer Laravel React. Minimal pengalaman 1-2 tahun, usia maksimal 28 tahun.",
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
