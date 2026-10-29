package crawler

import (
	"regexp"
	"strings"
)

var (
	// Negative keywords for non-target roles (general & excluded tech/management roles)
	negativeKeywords = []string{
		"supir", "driver sim", "satpam", "security", "apoteker", "perawat",
		"dokter", "kurir", "operator produksi", "jahit", "buruh", "pabrik",
		"cleaning service", "office boy", "penjaga toko", "pramuniaga",
		"devops", "site reliability", "cloud engineer", "network engineer", "sysadmin", "system administrator",
		"ai engineer", "machine learning", "ml engineer", "data scientist", "data analyst", "data engineer",
		"product manager", "project manager", "scrum master", "business analyst",
		"qa engineer", "quality assurance", "software tester",
		"ui/ux", "ui designer", "ux designer", "graphic designer",
		"mobile developer", "android developer", "ios developer", "flutter developer",
		"it support", "technical support", "helpdesk",
		"digital marketing", "social media specialist", "sales executive", "account executive",
	}

	// Positive keywords tailored to target roles: Web/Fullstack/Backend/Frontend, Web3/Blockchain, and Cafe/Barista
	positiveKeywords = []string{
		"fullstack", "full-stack", "full stack",
		"frontend", "front-end", "front end",
		"backend", "back-end", "back end",
		"web developer", "web programmer", "web engineer", "software engineer", "software developer",
		"developer", "programmer",
		"react", "nextjs", "next.js", "laravel", "php", "nodejs", "node.js",
		"javascript", "typescript", "golang", "fastapi",
		"web3", "blockchain", "smart contract", "solidity", "foundry", "defi",
		"barista", "coffee shop", "kedai kopi", "kitchen staff", "kitchen crew", "cook helper", "crew cafe", "cafe crew",
	}

	// Signals indicating an entry-level, junior, or <= 2 years role may also be present in the post
	entryOrMidSignals = []string{
		"fresh graduate", "freshgrad", "fresh grad", "entry level", "entry-level",
		"junior", "intern", "magang", "associate",
		"1 tahun", "1 thn", "2 tahun", "2 thn", "1-2 tahun", "0-1 tahun", "0-2 tahun",
		"1 year", "2 years", "1-2 years",
	}

	// Matches explicit >= 3..15 years experience requirements (avoids age limits like 25/30/35 tahun)
	highExpRegex = regexp.MustCompile(`(?i)\b(?:min(?:imal|\.)?\s*(?:pengalaman\s*)?(?:kerja\s*)?(?:[3-9]|1[0-5])\s*(?:\+|(?:-|s/?d|sampai)\s*\d+)?\s*(?:tahun|thn|years?|yrs?)|pengalaman\s*(?:kerja\s*)?(?:min(?:imal|\.)?\s*)?(?:[3-9]|1[0-5])\s*(?:\+|(?:-|s/?d|sampai)\s*\d+)?\s*(?:tahun|thn)|(?:[3-9]|1[0-5])\+\s*(?:tahun|thn|years?|yrs?)\s*(?:of\s+)?(?:pengalaman|experience)|at\s+least\s+(?:[3-9]|1[0-5])\s+years?)`)

	// Matches senior/leadership role titles on the headline line
	seniorHeadlineRegex = regexp.MustCompile(`(?i)\b(?:senior|sr\.|tech\s+lead|team\s+lead|engineering\s+manager|principal|staff\s+engineer|head\s+of|vp\s+of)\b`)

	whitespaceRegex = regexp.MustCompile(`\s+`)
)

// CleanText normalizes whitespace in text.
func CleanText(s string) string {
	return strings.TrimSpace(whitespaceRegex.ReplaceAllString(s, " "))
}

func hasEntryOrMidSignal(lowered string) bool {
	for _, sig := range entryOrMidSignals {
		if strings.Contains(lowered, sig) {
			return true
		}
	}
	return false
}

func isExcludedBySeniority(trimmedText, lowered string) bool {
	if hasEntryOrMidSignal(lowered) {
		return false
	}
	if highExpRegex.MatchString(lowered) {
		return true
	}
	headline := strings.SplitN(trimmedText, "\n", 2)[0]
	return seniorHeadlineRegex.MatchString(headline)
}

// ShouldInspectPost evaluates whether a post should be analyzed by Gemini.
// Returns false to quickly filter out irrelevant or clearly negative posts, saving AI quota.
func ShouldInspectPost(post RawPost) bool {
	trimmedText := strings.TrimSpace(post.Text)

	// Many telegram job channels post pure flyer images without captions.
	// In that case, if an image URL is present, we must inspect it.
	if trimmedText == "" && post.ImageURL != "" {
		return true
	}

	if trimmedText == "" {
		return false
	}

	lowered := strings.ToLower(trimmedText)

	if isExcludedBySeniority(trimmedText, lowered) {
		return false
	}

	hasPositive := false
	for _, pos := range positiveKeywords {
		if strings.Contains(lowered, pos) {
			hasPositive = true
			break
		}
	}

	hasNegative := false
	for _, neg := range negativeKeywords {
		if strings.Contains(lowered, neg) {
			hasNegative = true
			break
		}
	}

	// If it has explicitly negative professions and no positive keywords, discard immediately
	if hasNegative && !hasPositive {
		return false
	}

	// If positive keyword matches, inspect
	if hasPositive {
		return true
	}

	// If it has an image and mentions hiring/loker/lowongan, inspect
	if post.ImageURL != "" && (strings.Contains(lowered, "loker") || strings.Contains(lowered, "lowongan") || strings.Contains(lowered, "hiring") || strings.Contains(lowered, "rekrutmen")) {
		return true
	}

	return false
}
