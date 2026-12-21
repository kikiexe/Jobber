package crawler

import (
	"testing"
	"time"
)

func TestParseGreenhouseAndEvaluateATSJob(t *testing.T) {
	now := time.Now().UTC().Format(time.RFC3339)
	old := time.Now().UTC().Add(-20 * 24 * time.Hour).Format(time.RFC3339)

	sample := []byte(`{
		"jobs": [
			{
				"id": 1001,
				"title": "Junior Fullstack Engineer",
				"absolute_url": "https://boards.greenhouse.io/xendit/jobs/1001",
				"updated_at": "` + now + `",
				"location": {"name": "Jakarta, Indonesia"},
				"content": "<p>Build web apps with TypeScript, React, and Go. 1 year experience or fresh graduate welcome.</p>"
			},
			{
				"id": 1002,
				"title": "Senior Backend Engineer",
				"absolute_url": "https://boards.greenhouse.io/xendit/jobs/1002",
				"updated_at": "` + now + `",
				"location": {"name": "Jakarta, Indonesia"},
				"content": "<p>5+ years experience required.</p>"
			},
			{
				"id": 1003,
				"title": "Fullstack Engineer",
				"absolute_url": "https://boards.greenhouse.io/xendit/jobs/1003",
				"updated_at": "` + now + `",
				"location": {"name": "London, United Kingdom"},
				"content": "<p>React and Node.js</p>"
			},
			{
				"id": 1004,
				"title": "Backend Developer",
				"absolute_url": "https://boards.greenhouse.io/xendit/jobs/1004",
				"updated_at": "` + now + `",
				"location": {"name": "Singapore"},
				"content": "<p>Requires C# and ASP.NET Core experience.</p>"
			},
			{
				"id": 1005,
				"title": "Frontend Developer",
				"absolute_url": "https://boards.greenhouse.io/xendit/jobs/1005",
				"updated_at": "` + old + `",
				"location": {"name": "Jakarta, Indonesia"},
				"content": "<p>React and TypeScript</p>"
			},
			{
				"id": 1006,
				"title": "Backend Engineer",
				"absolute_url": "https://boards.greenhouse.io/xendit/jobs/1006",
				"updated_at": "` + now + `",
				"location": {"name": "Singapore"},
				"content": "<p>Minimum 3 years of experience building Go services.</p>"
			}
		]
	}`)

	board := ATSBoard{Company: "Xendit", Provider: "greenhouse", Slug: "xendit"}
	rawJobs, err := ParseGreenhouseJSON(sample, board)
	if err != nil {
		t.Fatalf("ParseGreenhouseJSON failed: %v", err)
	}
	if len(rawJobs) != 6 {
		t.Fatalf("expected 6 parsed jobs, got %d", len(rawJobs))
	}

	var admitted []string
	for _, rj := range rawJobs {
		if job, ok := evaluateATSJob(rj, nil); ok {
			admitted = append(admitted, job.ID)
		}
	}

	if len(admitted) != 1 || admitted[0] != "ats:gh:xendit:1001" {
		t.Fatalf("expected only ats:gh:xendit:1001 admitted, got %v", admitted)
	}
}

func TestParseAshbyAndWorkableJSON(t *testing.T) {
	now := time.Now().UTC().Format(time.RFC3339)

	ashbyData := []byte(`{
		"jobs": [
			{
				"id": "abc-1",
				"title": "Software Engineer (Frontend)",
				"location": "Jakarta, Indonesia",
				"jobUrl": "https://jobs.ashbyhq.com/flip/abc-1",
				"publishedAt": "` + now + `",
				"descriptionPlain": "React, TypeScript. Entry level welcome."
			}
		]
	}`)
	ashbyJobs, err := ParseAshbyJSON(ashbyData, ATSBoard{Company: "Flip", Provider: "ashby", Slug: "flip"})
	if err != nil || len(ashbyJobs) != 1 {
		t.Fatalf("ParseAshbyJSON failed: len=%d err=%v", len(ashbyJobs), err)
	}
	if _, ok := evaluateATSJob(ashbyJobs[0], nil); !ok {
		t.Fatalf("expected Ashby Indonesia job to be admitted")
	}

	leverData := []byte(`[
		{
			"id": "lv-1",
			"text": "Junior Backend Engineer",
			"hostedUrl": "https://jobs.lever.co/vida/lv-1",
			"createdAt": ` + func() string { return "1796600000000" }() + `,
			"categories": {"location": "Jakarta, Indonesia"},
			"descriptionPlain": "Node.js, TypeScript, PostgreSQL. 1 year experience."
		}
	]`)
	leverJobs, err := ParseLeverJSON(leverData, ATSBoard{Company: "Vida", Provider: "lever", Slug: "vida"})
	if err != nil || len(leverJobs) != 1 {
		t.Fatalf("ParseLeverJSON failed: len=%d err=%v", len(leverJobs), err)
	}
	if _, ok := evaluateATSJob(leverJobs[0], nil); !ok {
		t.Fatalf("expected Lever Indonesia job to be admitted")
	}

	workableData := []byte(`{
		"results": [
			{
				"shortcode": "W123",
				"title": "Backend Engineer",
				"published": "` + time.Now().UTC().Format("2006-01-02") + `",
				"location": {"city": "Jakarta", "country": "Indonesia"}
			}
		]
	}`)
	workableJobs, err := ParseWorkableJSON(workableData, ATSBoard{Company: "Ajaib", Provider: "workable", Slug: "ajaib"})
	if err != nil || len(workableJobs) != 1 {
		t.Fatalf("ParseWorkableJSON failed: len=%d err=%v", len(workableJobs), err)
	}
	job, ok := evaluateATSJob(workableJobs[0], nil)
	if !ok || job.Destination != "https://apply.workable.com/ajaib/j/W123/" {
		t.Fatalf("expected Workable Indonesia job admitted with URL, got ok=%v job=%+v", ok, job)
	}
}
