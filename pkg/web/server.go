package web

import (
	_ "embed"
	"encoding/json"
	"fmt"
	"log"
	"net/http"
	"strings"

	"jobber/pkg/digest"
)

//go:embed index.html
var indexHTML []byte

type Server struct {
	store       *digest.Store
	botUsername string
	port        string
}

// NewServer initializes a new WebApp & Healthcheck HTTP server.
func NewServer(store *digest.Store, botUsername, port string) *Server {
	if port == "" {
		port = "8080"
	}
	return &Server{
		store:       store,
		botUsername: botUsername,
		port:        port,
	}
}

type JobsResponse struct {
	BotUsername string   `json:"bot_username"`
	TotalEmail  int      `json:"total_email"`
	TotalManual int      `json:"total_manual"`
	EmailJobs   []JobDTO `json:"email_jobs"`
	ManualJobs  []JobDTO `json:"manual_jobs"`
}

type JobDTO struct {
	ID           string   `json:"id"`
	CleanID      string   `json:"clean_id"`
	Category     string   `json:"category"`
	Company      string   `json:"company"`
	Position     string   `json:"position"`
	Destination  string   `json:"destination"`
	SubjectHint  string   `json:"subject_hint"`
	Notes        string   `json:"notes"`
	Description  string   `json:"description"`
	Skills       []string `json:"skills"`
	SourceName   string   `json:"source_name"`
	SourceURL    string   `json:"source_url"`
	DiscoveredAt string   `json:"discovered_at"`
}

var skillMatchers = []struct {
	label    string
	keywords []string
}{
	{"Laravel", []string{"laravel"}},
	{"PHP", []string{" php", "php,", "php/", "(php"}},
	{"React", []string{"react"}},
	{"Next.js", []string{"next.js", "nextjs"}},
	{"Svelte", []string{"svelte"}},
	{"Vue", []string{"vue.js", "vuejs", " vue"}},
	{"TypeScript", []string{"typescript"}},
	{"JavaScript", []string{"javascript"}},
	{"Node.js", []string{"node.js", "nodejs"}},
	{"Golang", []string{"golang", " go ", " go,", " go/", "(go)"}},
	{"Python", []string{"python"}},
	{"FastAPI", []string{"fastapi"}},
	{"Flutter", []string{"flutter"}},
	{"Solidity", []string{"solidity"}},
	{"Web3", []string{"web3", "blockchain", "smart contract"}},
	{"PostgreSQL", []string{"postgresql", "postgres"}},
	{"MySQL", []string{"mysql"}},
	{"Redis", []string{"redis"}},
	{"Docker", []string{"docker"}},
	{"REST API", []string{"rest api", "restful"}},
	{"GraphQL", []string{"graphql"}},
	{"Tailwind", []string{"tailwind"}},
	{"Remote", []string{"remote", "wfh"}},
	{"Barista", []string{"barista", "espresso", "coffee"}},
}

func extractSkillTags(position, notes, rawText string) []string {
	haystack := " " + strings.ToLower(position+" "+notes+" "+rawText) + " "
	var tags []string
	for _, m := range skillMatchers {
		for _, kw := range m.keywords {
			if strings.Contains(haystack, kw) {
				tags = append(tags, m.label)
				break
			}
		}
		if len(tags) >= 6 {
			break
		}
	}
	return tags
}

func trimDescription(raw string) string {
	cleaned := strings.TrimSpace(raw)
	if len(cleaned) > 1200 {
		return cleaned[:1200] + "..."
	}
	return cleaned
}

// Start launches the HTTP server in a separate background goroutine.
func (s *Server) Start() {
	mux := http.NewServeMux()

	// 1. Root: Serves the Telegram Mini App SPA
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/" {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Header().Set("Cache-Control", "no-cache, no-store, must-revalidate")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write(indexHTML)
	})

	// 2. Healthcheck endpoint
	mux.HandleFunc("/health", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		w.WriteHeader(http.StatusOK)
		fmt.Fprintln(w, "Jobber Bot is online and running.")
	})

	// 3. API endpoint for Mini App
	mux.HandleFunc("/api/jobs", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		w.Header().Set("Access-Control-Allow-Origin", "*")

		emailJobs := s.store.GetEmailJobs()
		manualJobs := s.store.GetManualJobs()

		toDTO := func(jobs []digest.QueuedJob) []JobDTO {
			dtos := make([]JobDTO, 0, len(jobs))
			for _, j := range jobs {
				dtos = append(dtos, JobDTO{
					ID:           j.ID,
					CleanID:      digest.NormalizeJobID(j.ID),
					Category:     j.Category,
					Company:      j.Company,
					Position:     j.Position,
					Destination:  j.Destination,
					SubjectHint:  j.SubjectHint,
					Notes:        j.Notes,
					Description:  trimDescription(j.RawText),
					Skills:       extractSkillTags(j.Position, j.Notes, j.RawText),
					SourceName:   j.SourceName,
					SourceURL:    j.SourceURL,
					DiscoveredAt: j.DiscoveredAt.Format("02 Jan 15:04 WIB"),
				})
			}
			return dtos
		}

		resp := JobsResponse{
			BotUsername: s.botUsername,
			TotalEmail:  len(emailJobs),
			TotalManual: len(manualJobs),
			EmailJobs:   toDTO(emailJobs),
			ManualJobs:  toDTO(manualJobs),
		}

		_ = json.NewEncoder(w).Encode(resp)
	})

	go func() {
		log.Printf("Web: Mini App & Healthcheck server listening on port %s", s.port)
		if err := http.ListenAndServe(":"+s.port, mux); err != nil {
			log.Printf("Web: Server error: %v", err)
		}
	}()
}
