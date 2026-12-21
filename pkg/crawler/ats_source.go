package crawler

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"log"
	"strings"
	"time"

	"jobber/pkg/digest"
	"jobber/pkg/gemini"
	"jobber/pkg/httputil"
)

// ATSBoard defines a public zero-auth ATS job board to crawl without AI quota.
type ATSBoard struct {
	Company  string
	Provider string // "greenhouse", "ashby", "lever", or "workable"
	Slug     string
}

// DefaultIndonesiaBoards lists verified live ATS boards for Indonesian tech/fintech/Web3 companies.
var DefaultIndonesiaBoards = []ATSBoard{
	{Company: "Xendit", Provider: "greenhouse", Slug: "xendit"},
	{Company: "Flip", Provider: "greenhouse", Slug: "flip"},
	{Company: "Flip", Provider: "ashby", Slug: "flip"},
	{Company: "Kargo", Provider: "greenhouse", Slug: "kargo"},
	{Company: "Kargo", Provider: "ashby", Slug: "kargo"},
	{Company: "Reku", Provider: "ashby", Slug: "reku"},
	{Company: "Vida", Provider: "lever", Slug: "vida"},
	{Company: "Ajaib", Provider: "workable", Slug: "ajaib"},
	{Company: "Amartha", Provider: "workable", Slug: "amartha"},
}

type atsRawJob struct {
	ID          string
	Company     string
	Provider    string
	Slug        string
	Title       string
	Location    string
	URL         string
	Description string
	PublishedAt time.Time
}

// DirectATSSource fetches structured jobs from public ATS JSON APIs and filters them locally with zero AI calls.
type DirectATSSource struct {
	boards    []ATSBoard
	blacklist []string
	client    *httputil.Client
}

func NewDirectATSSource(boards []ATSBoard, blacklist []string, client *httputil.Client) *DirectATSSource {
	return &DirectATSSource{
		boards:    boards,
		blacklist: blacklist,
		client:    client,
	}
}

// FetchAdmittedJobs fetches all configured ATS boards and returns only jobs passing strict local filters.
func (s *DirectATSSource) FetchAdmittedJobs(ctx context.Context) (admitted []digest.QueuedJob, totalFetched int, errCount int) {
	for _, board := range s.boards {
		select {
		case <-ctx.Done():
			return admitted, totalFetched, errCount
		default:
		}

		rawJobs, err := s.fetchBoard(ctx, board)
		if err != nil {
			log.Printf("ATS fetch error for %s (%s): %v", board.Company, board.Provider, err)
			errCount++
			continue
		}

		totalFetched += len(rawJobs)
		for _, rj := range rawJobs {
			if job, ok := evaluateATSJob(rj, s.blacklist); ok {
				admitted = append(admitted, job)
			}
		}

		if err := sleepWithContext(ctx, 250*time.Millisecond); err != nil {
			return admitted, totalFetched, errCount
		}
	}

	return admitted, totalFetched, errCount
}

func (s *DirectATSSource) fetchBoard(ctx context.Context, board ATSBoard) ([]atsRawJob, error) {
	switch board.Provider {
	case "greenhouse":
		return s.fetchGreenhouse(ctx, board)
	case "ashby":
		return s.fetchAshby(ctx, board)
	case "lever":
		return s.fetchLever(ctx, board)
	case "workable":
		return s.fetchWorkable(ctx, board)
	default:
		return nil, fmt.Errorf("unsupported ATS provider: %s", board.Provider)
	}
}

// --- Greenhouse ---

type greenhouseResponse struct {
	Jobs []struct {
		ID          int64  `json:"id"`
		Title       string `json:"title"`
		AbsoluteURL string `json:"absolute_url"`
		UpdatedAt   string `json:"updated_at"`
		Content     string `json:"content"`
		Location    struct {
			Name string `json:"name"`
		} `json:"location"`
	} `json:"jobs"`
}

const maxATSJSONBytes = 25 * 1024 * 1024 // 25 MB for large multi-hundred-job ATS boards (Agoda, Airwallex, OKX)

func (s *DirectATSSource) fetchGreenhouse(ctx context.Context, board ATSBoard) ([]atsRawJob, error) {
	url := fmt.Sprintf("https://boards-api.greenhouse.io/v1/boards/%s/jobs?content=true", board.Slug)
	data, _, err := s.client.GetBytes(ctx, url, maxATSJSONBytes)
	if err != nil {
		return nil, err
	}
	return ParseGreenhouseJSON(data, board)
}

func ParseGreenhouseJSON(data []byte, board ATSBoard) ([]atsRawJob, error) {
	var resp greenhouseResponse
	if err := json.Unmarshal(data, &resp); err != nil {
		return nil, err
	}
	jobs := make([]atsRawJob, 0, len(resp.Jobs))
	for _, item := range resp.Jobs {
		if item.Title == "" || item.AbsoluteURL == "" {
			continue
		}
		var pub time.Time
		if item.UpdatedAt != "" {
			if t, err := time.Parse(time.RFC3339, item.UpdatedAt); err == nil {
				pub = t
			}
		}
		jobs = append(jobs, atsRawJob{
			ID:          fmt.Sprintf("ats:gh:%s:%d", board.Slug, item.ID),
			Company:     board.Company,
			Provider:    "Greenhouse",
			Slug:        board.Slug,
			Title:       strings.TrimSpace(item.Title),
			Location:    strings.TrimSpace(item.Location.Name),
			URL:         strings.TrimSpace(item.AbsoluteURL),
			Description: ExtractHTMLFragmentText(item.Content),
			PublishedAt: pub,
		})
	}
	return jobs, nil
}

// --- Ashby ---

type ashbyResponse struct {
	Jobs []struct {
		ID               string `json:"id"`
		Title            string `json:"title"`
		Location         string `json:"location"`
		JobURL           string `json:"jobUrl"`
		PublishedAt      string `json:"publishedAt"`
		DescriptionPlain string `json:"descriptionPlain"`
	} `json:"jobs"`
}

func (s *DirectATSSource) fetchAshby(ctx context.Context, board ATSBoard) ([]atsRawJob, error) {
	url := fmt.Sprintf("https://api.ashbyhq.com/posting-api/job-board/%s", board.Slug)
	data, _, err := s.client.GetBytes(ctx, url, maxATSJSONBytes)
	if err != nil {
		return nil, err
	}
	return ParseAshbyJSON(data, board)
}

func ParseAshbyJSON(data []byte, board ATSBoard) ([]atsRawJob, error) {
	var resp ashbyResponse
	if err := json.Unmarshal(data, &resp); err != nil {
		return nil, err
	}
	jobs := make([]atsRawJob, 0, len(resp.Jobs))
	for _, item := range resp.Jobs {
		if item.Title == "" || item.JobURL == "" {
			continue
		}
		var pub time.Time
		if item.PublishedAt != "" {
			if t, err := time.Parse(time.RFC3339, item.PublishedAt); err == nil {
				pub = t
			}
		}
		jobs = append(jobs, atsRawJob{
			ID:          fmt.Sprintf("ats:ashby:%s:%s", board.Slug, item.ID),
			Company:     board.Company,
			Provider:    "Ashby",
			Slug:        board.Slug,
			Title:       strings.TrimSpace(item.Title),
			Location:    strings.TrimSpace(item.Location),
			URL:         strings.TrimSpace(item.JobURL),
			Description: strings.TrimSpace(item.DescriptionPlain),
			PublishedAt: pub,
		})
	}
	return jobs, nil
}

// --- Lever ---

type leverPosting struct {
	ID               string `json:"id"`
	Text             string `json:"text"`
	HostedURL        string `json:"hostedUrl"`
	CreatedAt        int64  `json:"createdAt"`
	DescriptionPlain string `json:"descriptionPlain"`
	Categories       struct {
		Location string `json:"location"`
	} `json:"categories"`
}

func (s *DirectATSSource) fetchLever(ctx context.Context, board ATSBoard) ([]atsRawJob, error) {
	url := fmt.Sprintf("https://api.lever.co/v0/postings/%s?mode=json", board.Slug)
	data, _, err := s.client.GetBytes(ctx, url, maxATSJSONBytes)
	if err != nil {
		return nil, err
	}
	return ParseLeverJSON(data, board)
}

func ParseLeverJSON(data []byte, board ATSBoard) ([]atsRawJob, error) {
	var resp []leverPosting
	if err := json.Unmarshal(data, &resp); err != nil {
		return nil, err
	}
	jobs := make([]atsRawJob, 0, len(resp))
	for _, item := range resp {
		if item.Text == "" || item.HostedURL == "" {
			continue
		}
		var pub time.Time
		if item.CreatedAt > 0 {
			pub = time.UnixMilli(item.CreatedAt)
		}
		jobs = append(jobs, atsRawJob{
			ID:          fmt.Sprintf("ats:lever:%s:%s", board.Slug, item.ID),
			Company:     board.Company,
			Provider:    "Lever",
			Slug:        board.Slug,
			Title:       strings.TrimSpace(item.Text),
			Location:    strings.TrimSpace(item.Categories.Location),
			URL:         strings.TrimSpace(item.HostedURL),
			Description: strings.TrimSpace(item.DescriptionPlain),
			PublishedAt: pub,
		})
	}
	return jobs, nil
}

// --- Workable ---

type workableResponse struct {
	Results []struct {
		Shortcode string `json:"shortcode"`
		Title     string `json:"title"`
		Published string `json:"published"`
		Location  struct {
			Country string `json:"country"`
			City    string `json:"city"`
		} `json:"location"`
	} `json:"results"`
}

func (s *DirectATSSource) fetchWorkable(ctx context.Context, board ATSBoard) ([]atsRawJob, error) {
	url := fmt.Sprintf("https://apply.workable.com/api/v3/accounts/%s/jobs", board.Slug)
	payload := []byte(`{"query":"","location":[],"department":[],"worktype":[],"remote":[]}`)
	data, err := s.client.PostJSON(ctx, url, bytes.NewReader(payload), nil, httputil.MaxHTMLBytes)
	if err != nil {
		return nil, err
	}
	return ParseWorkableJSON(data, board)
}

func ParseWorkableJSON(data []byte, board ATSBoard) ([]atsRawJob, error) {
	var resp workableResponse
	if err := json.Unmarshal(data, &resp); err != nil {
		return nil, err
	}
	jobs := make([]atsRawJob, 0, len(resp.Results))
	for _, item := range resp.Results {
		if item.Title == "" || item.Shortcode == "" {
			continue
		}
		var pub time.Time
		if item.Published != "" {
			if t, err := time.Parse(time.RFC3339, item.Published); err == nil {
				pub = t
			} else if t, err := time.Parse("2006-01-02", item.Published); err == nil {
				pub = t
			}
		}
		locParts := []string{}
		if c := strings.TrimSpace(item.Location.City); c != "" {
			locParts = append(locParts, c)
		}
		if co := strings.TrimSpace(item.Location.Country); co != "" {
			locParts = append(locParts, co)
		}
		jobs = append(jobs, atsRawJob{
			ID:          fmt.Sprintf("ats:workable:%s:%s", board.Slug, item.Shortcode),
			Company:     board.Company,
			Provider:    "Workable",
			Slug:        board.Slug,
			Title:       strings.TrimSpace(item.Title),
			Location:    strings.Join(locParts, ", "),
			URL:         fmt.Sprintf("https://apply.workable.com/%s/j/%s/", board.Slug, item.Shortcode),
			PublishedAt: pub,
		})
	}
	return jobs, nil
}

// evaluateATSJob applies all deterministic rules (<= 14d age, ASEAN location, target role, <= 1y exp, target stack, blacklist).
func evaluateATSJob(rj atsRawJob, blacklist []string) (digest.QueuedJob, bool) {
	// 1. Staleness check (14 days)
	if !rj.PublishedAt.IsZero() && time.Since(rj.PublishedAt) > MaxPostAge {
		return digest.QueuedJob{}, false
	}

	// 2. Blacklist check
	if MatchesBlacklist(blacklist, rj.Company, rj.Title, rj.URL) {
		return digest.QueuedJob{}, false
	}

	titleLower := strings.ToLower(rj.Title)

	// 3. Strict role title veto (negative role, senior/mid headline, excluded stack)
	if hasNegativeRole(titleLower) || seniorHeadlineRegex.MatchString(rj.Title) || excludedStackRegex.MatchString(titleLower) {
		return digest.QueuedJob{}, false
	}

	// Must match at least one positive target role keyword
	hasPos := false
	for _, pos := range positiveKeywords {
		if strings.Contains(titleLower, pos) {
			hasPos = true
			break
		}
	}
	if !hasPos {
		return digest.QueuedJob{}, false
	}

	// 4. Location requirement: Indonesia (any work mode) OR Remote in Malaysia/Singapore
	locLower := strings.ToLower(rj.Location)
	if !hasIndonesiaLocationSignal(locLower) && !isAllowedMySgRemote(locLower) {
		return digest.QueuedJob{}, false
	}

	// 5. Body description checks (country-eligibility, experience > 1 year, excluded stack)
	if rj.Description != "" {
		descLower := strings.ToLower(rj.Description)
		if countryEligibilityBlockRegex.MatchString(descLower) {
			return digest.QueuedJob{}, false
		}
		combinedLower := titleLower + "\n" + descLower
		if isExcludedBySeniority(rj.Title+"\n"+rj.Description, combinedLower) {
			return digest.QueuedJob{}, false
		}
		if excludedStackRegex.MatchString(descLower) {
			return digest.QueuedJob{}, false
		}
	}

	discoveredAt := rj.PublishedAt
	if discoveredAt.IsZero() {
		discoveredAt = time.Now()
	}

	notes := fmt.Sprintf("Lokasi: %s (Direct ATS %s).", rj.Location, rj.Provider)
	rawDesc := CleanText(rj.Description)
	if len(rawDesc) > 1200 {
		rawDesc = rawDesc[:1200] + "..."
	}
	if rawDesc != "" {
		snippet := rawDesc
		if len(snippet) > 180 {
			snippet = snippet[:180] + "..."
		}
		notes = fmt.Sprintf("Lokasi: %s. %s", rj.Location, snippet)
	}

	return digest.QueuedJob{
		ID:           rj.ID,
		Category:     "DEV",
		ApplyType:    gemini.ApplyTypeLink,
		Company:      rj.Company,
		Position:     rj.Title,
		Destination:  rj.URL,
		Notes:        notes,
		SourceName:   fmt.Sprintf("ATS %s", rj.Company),
		SourceURL:    rj.URL,
		RawText:      rawDesc,
		DiscoveredAt: discoveredAt,
	}, true
}
