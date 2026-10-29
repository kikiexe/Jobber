package config

import (
	"bufio"
	"fmt"
	"os"
	"strconv"
	"strings"
)

type Config struct {
	TelegramBotToken        string
	GeminiAPIKey            string
	GeminiModel             string
	SMTPHost                string
	SMTPPort                int
	SMTPUser                string
	SMTPPass                string
	DefaultSenderName       string
	DevCVPath               string
	DevPortfolioPath        string
	DevCVSummaryPath        string
	FnBCVPath               string
	FnBCVSummaryPath        string
	AllowedTelegramUsername string

	// New optional fields for autonomous discovery and daily digest
	OwnerChatID        int64
	TelegramJobChannels []string
	SearchQueries       []string
	SerperAPIKey       string
	DigestHour         int
	DigestMinute       int
	ScanIntervalHours  int
	MaxPostsPerScan    int
}

// Default queries when JOB_SEARCH_QUERIES is not configured
var defaultSearchQueries = []string{
	"loker software developer jakarta OR remote \"email\" -site:youtube.com",
	"lowongan backend frontend golang react \"email\" -site:youtube.com",
	"lowongan barista cafe jakarta OR bandung OR yogyakarta \"email\" -site:youtube.com",
	"site:threads.net (\"loker developer\" OR \"loker programmer\" OR \"loker barista\") \"email\"",
	"site:linkedin.com/posts (\"hiring software\" OR \"loker barista\" OR \"hiring barista\") (\"kirim cv\" OR \"email\")",
}

// Default telegram job channels when TG_JOB_CHANNELS is not configured
var defaultTelegramChannels = []string{
	"LokerDeveloper",
	"infolokerblog",
	"lokerblog",
	"disnakerja",
}

// ResolveCVAssets selects the appropriate CV label, primary CV path, and attachments based on category.
func (c *Config) ResolveCVAssets(category string) (categoryLabel string, selectedCV string, attachments []string) {
	if strings.EqualFold(category, "FNB") {
		categoryLabel = "Barista / Food & Beverage"
		selectedCV = c.FnBCVPath
		attachments = []string{c.FnBCVPath}
		return categoryLabel, selectedCV, attachments
	}

	categoryLabel = "Software / Fullstack Developer"
	selectedCV = c.DevCVPath
	attachments = []string{c.DevCVPath}
	if c.DevPortfolioPath != "" {
		attachments = append(attachments, c.DevPortfolioPath)
	}
	return categoryLabel, selectedCV, attachments
}

// LoadConfig parses the configuration key-value pairs from the environment file.
func LoadConfig(envPath string) (*Config, error) {
	if _, err := os.Stat(envPath); os.IsNotExist(err) {
		return nil, fmt.Errorf("config file %s does not exist", envPath)
	}

	file, err := os.Open(envPath)
	if err != nil {
		return nil, fmt.Errorf("failed to open config file: %w", err)
	}
	defer file.Close()

	envVars := make(map[string]string)
	scanner := bufio.NewScanner(file)
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		parts := strings.SplitN(line, "=", 2)
		if len(parts) != 2 {
			continue
		}
		key := strings.TrimSpace(parts[0])
		value := strings.TrimSpace(parts[1])
		if (strings.HasPrefix(value, "\"") && strings.HasSuffix(value, "\"")) ||
			(strings.HasPrefix(value, "'") && strings.HasSuffix(value, "'")) {
			value = value[1 : len(value)-1]
		}
		envVars[key] = value
	}

	if err := scanner.Err(); err != nil {
		return nil, fmt.Errorf("failed to read config file: %w", err)
	}

	model := envVars["GEMINI_MODEL"]
	if model == "" {
		model = "gemini-3.8-flash"
	}

	cfg := &Config{
		TelegramBotToken:        envVars["TELEGRAM_BOT_TOKEN"],
		GeminiAPIKey:            envVars["GEMINI_API_KEY"],
		GeminiModel:             model,
		SMTPHost:                envVars["SMTP_HOST"],
		SMTPUser:                envVars["SMTP_USER"],
		SMTPPass:                envVars["SMTP_PASS"],
		DefaultSenderName:       envVars["DEFAULT_SENDER_NAME"],
		DevCVPath:               envVars["DEV_CV_PATH"],
		DevPortfolioPath:        envVars["DEV_PORTFOLIO_PATH"],
		DevCVSummaryPath:        envVars["DEV_CV_SUMMARY_PATH"],
		FnBCVPath:               envVars["FNB_CV_PATH"],
		FnBCVSummaryPath:        envVars["FNB_CV_SUMMARY_PATH"],
		AllowedTelegramUsername: envVars["ALLOWED_TELEGRAM_USERNAME"],

		// Defaults for optional fields
		SerperAPIKey:      envVars["SERPER_API_KEY"],
		DigestHour:        8,
		DigestMinute:      0,
		ScanIntervalHours: 6,
		MaxPostsPerScan:   8,
	}

	portStr := envVars["SMTP_PORT"]
	if portStr != "" {
		port, err := strconv.Atoi(portStr)
		if err != nil {
			return nil, fmt.Errorf("invalid SMTP_PORT: %s", portStr)
		}
		cfg.SMTPPort = port
	}

	if chatIDStr := envVars["TELEGRAM_CHAT_ID"]; chatIDStr != "" {
		chatID, err := strconv.ParseInt(chatIDStr, 10, 64)
		if err != nil {
			return nil, fmt.Errorf("invalid TELEGRAM_CHAT_ID: %s", chatIDStr)
		}
		cfg.OwnerChatID = chatID
	}

	if chVal, ok := envVars["TG_JOB_CHANNELS"]; ok {
		trimmed := strings.TrimSpace(chVal)
		if strings.EqualFold(trimmed, "none") {
			cfg.TelegramJobChannels = []string{}
		} else if trimmed != "" {
			parts := strings.Split(trimmed, ",")
			var channels []string
			for _, p := range parts {
				cleaned := strings.TrimPrefix(strings.TrimSpace(p), "@")
				if cleaned != "" {
					channels = append(channels, cleaned)
				}
			}
			cfg.TelegramJobChannels = channels
		} else {
			cfg.TelegramJobChannels = defaultTelegramChannels
		}
	} else {
		cfg.TelegramJobChannels = defaultTelegramChannels
	}

	if qVal, ok := envVars["JOB_SEARCH_QUERIES"]; ok {
		trimmed := strings.TrimSpace(qVal)
		if strings.EqualFold(trimmed, "none") {
			cfg.SearchQueries = []string{}
		} else if trimmed != "" {
			parts := strings.Split(trimmed, "|")
			var queries []string
			for _, p := range parts {
				q := strings.TrimSpace(p)
				if q != "" {
					queries = append(queries, q)
				}
			}
			cfg.SearchQueries = queries
		} else {
			cfg.SearchQueries = defaultSearchQueries
		}
	} else {
		cfg.SearchQueries = defaultSearchQueries
	}

	if dhStr := envVars["DIGEST_HOUR"]; dhStr != "" {
		dh, err := strconv.Atoi(dhStr)
		if err != nil || dh < 0 || dh > 23 {
			return nil, fmt.Errorf("invalid DIGEST_HOUR (0..23): %s", dhStr)
		}
		cfg.DigestHour = dh
	}

	if dmStr := envVars["DIGEST_MINUTE"]; dmStr != "" {
		dm, err := strconv.Atoi(dmStr)
		if err != nil || dm < 0 || dm > 59 {
			return nil, fmt.Errorf("invalid DIGEST_MINUTE (0..59): %s", dmStr)
		}
		cfg.DigestMinute = dm
	}

	if sihStr := envVars["SCAN_INTERVAL_HOURS"]; sihStr != "" {
		sih, err := strconv.Atoi(sihStr)
		if err != nil || sih < 1 {
			return nil, fmt.Errorf("invalid SCAN_INTERVAL_HOURS (min 1): %s", sihStr)
		}
		cfg.ScanIntervalHours = sih
	}

	if mppsStr := envVars["MAX_POSTS_PER_SCAN"]; mppsStr != "" {
		mpps, err := strconv.Atoi(mppsStr)
		if err != nil || mpps < 1 {
			return nil, fmt.Errorf("invalid MAX_POSTS_PER_SCAN (min 1): %s", mppsStr)
		}
		cfg.MaxPostsPerScan = mpps
	}

	// Validate required fields
	if cfg.TelegramBotToken == "" {
		return nil, fmt.Errorf("TELEGRAM_BOT_TOKEN is required in %s", envPath)
	}
	if cfg.GeminiAPIKey == "" {
		return nil, fmt.Errorf("GEMINI_API_KEY is required in %s", envPath)
	}
	if cfg.SMTPHost == "" {
		return nil, fmt.Errorf("SMTP_HOST is required in %s", envPath)
	}
	if cfg.SMTPPort == 0 {
		return nil, fmt.Errorf("SMTP_PORT is required in %s", envPath)
	}
	if cfg.SMTPUser == "" {
		return nil, fmt.Errorf("SMTP_USER is required in %s", envPath)
	}
	if cfg.SMTPPass == "" {
		return nil, fmt.Errorf("SMTP_PASS is required in %s", envPath)
	}
	if cfg.DevCVPath == "" {
		return nil, fmt.Errorf("DEV_CV_PATH is required in %s", envPath)
	}
	if cfg.DevCVSummaryPath == "" {
		return nil, fmt.Errorf("DEV_CV_SUMMARY_PATH is required in %s", envPath)
	}
	if cfg.FnBCVPath == "" {
		return nil, fmt.Errorf("FNB_CV_PATH is required in %s", envPath)
	}
	if cfg.FnBCVSummaryPath == "" {
		return nil, fmt.Errorf("FNB_CV_SUMMARY_PATH is required in %s", envPath)
	}
	if cfg.AllowedTelegramUsername == "" {
		return nil, fmt.Errorf("ALLOWED_TELEGRAM_USERNAME is required in %s", envPath)
	}

	return cfg, nil
}

// CheckPermissions alerts the user if the config file has insecure permission settings.
func CheckPermissions(envPath string) {
	info, err := os.Stat(envPath)
	if err != nil {
		return
	}

	mode := info.Mode().Perm()
	if mode&0o077 != 0 {
		fmt.Printf("WARNING: file %s has insecure permissions: %04o. Recommended permissions: 0600 (chmod 600 %s)\n", envPath, mode, envPath)
	}
}
