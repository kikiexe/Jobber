package crawler

import (
	"net/mail"
	"regexp"
	"strings"
	"time"

	"jobber/pkg/digest"
	"jobber/pkg/gemini"
)

const (
	// MaxPostAge rejects stale crawled posts older than 14 days (2 weeks) before AI inspection.
	MaxPostAge = 14 * 24 * time.Hour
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

	// Signals indicating an entry-level, junior, or <= 1 year role may also be present in the post
	entryLevelSignals = []string{
		"fresh graduate", "freshgrad", "fresh grad", "entry level", "entry-level",
		"junior", "intern", "magang", "associate",
		"0-1 tahun", "0-1 thn", "1 tahun", "1 thn",
		"0-1 year", "0-1 years", "1 year",
	}

	// Matches explicit "> 1 year" phrasing separately so it cannot falsely trigger "1 tahun" / "1 year" entry signals
	moreThanOneYearRegex = regexp.MustCompile(`(?i)\b(?:lebih\s+dari|more\s+than|over)\s+1\s*(?:tahun|thn|years?|yrs?)\b|>\s*1\s*(?:tahun|thn|years?|yrs?)\b`)

	// Matches explicit > 1 year (>= 2..15 years) experience requirements (avoids age limits like 25/30/35 tahun)
	highExpRegex = regexp.MustCompile(`(?i)\b(?:min(?:imal|\.)?\s*(?:pengalaman\s*)?(?:kerja\s*)?(?:[2-9]|1[0-5])\s*(?:\+|(?:-|s/?d|sampai)\s*\d+)?\s*(?:tahun|thn|years?|yrs?)|pengalaman\s*(?:kerja\s*)?(?:min(?:imal|\.)?\s*)?(?:[2-9]|1[0-5])\s*(?:\+|(?:-|s/?d|sampai)\s*\d+)?\s*(?:tahun|thn|years?|yrs?)|(?:[2-9]|1[0-5])\s*\+?\s*(?:tahun|thn|years?|yrs?)\s*(?:of\s+)?(?:pengalaman|experience)|at\s+least\s+(?:[2-9]|1[0-5])\s+years?)`)

	// Matches mid/senior/leadership role titles on the headline line
	seniorHeadlineRegex = regexp.MustCompile(`(?i)\b(?:senior|sr\.|mid[\s-]?level|middle|tech\s+lead|team\s+lead|engineering\s+manager|principal|staff\s+engineer|architect|head\s+of|vp\s+of)\b`)

	// Indonesia cities, regions, and timezone markers
	indonesiaLocationSignals = []string{
		"indonesia", "jakarta", "bandung", "surabaya", "yogyakarta", "jogja", "sleman", "bantul",
		"bali", "denpasar", "semarang", "medan", "makassar", "tangerang", "bekasi", "depok",
		"bogor", "malang", "solo", "surakarta", "palembang", "batam", "balikpapan", "samarinda",
		"klaten", "magelang", "purwokerto", "cirebon", "karawang", "cikarang", "lampung",
		"padang", "pekanbaru", "manado", "pontianak", "banjarmasin", "lombok", "mataram",
		"jabodetabek", "wib", "wita", "wit",
	}

	// Explicit non-Indonesia countries, regions, major cities, and unambiguous foreign ccTLDs
	nonIndonesiaLocationRegex = regexp.MustCompile(`(?i)\b(?:singapore|singapura|malaysia|kuala\s+lumpur|penang|johor|thailand|bangkok|vietnam|ho\s+chi\s+minh|hanoi|philippines|filipina|manila|cebu|brunei|cambodia|kamboja|phnom\s+penh|laos|myanmar|united\s+states|u\.s\.a\.?|usa|us\s+only|us-based|in\s+the\s+us|united\s+kingdom|uk\s+only|uk-based|in\s+the\s+uk|england|scotland|europe|eu\s+only|eu-based|emea|latam|north\s+america|canada|australia|new\s+zealand|india|pakistan|bangladesh|japan|south\s+korea|china|hong\s+kong|taiwan|germany|france|netherlands|spain|italy|poland|sweden|switzerland|ireland|dubai|uae|united\s+arab\s+emirates|saudi\s+arabia|qatar|brazil|mexico|nigeria|south\s+africa|london|new\s+york|san\s+francisco|los\s+angeles|seattle|austin|chicago|boston|toronto|vancouver|sydney|melbourne|berlin|amsterdam|paris|dublin|bangalore|bengaluru|mumbai|hyderabad|pune|delhi|tokyo|seoul)\b|\.(?:co\.uk|org\.uk|com\.au|com\.sg|com\.my)\b`)

	// Strict non-Indonesia ccTLD check for email/URL destinations (outside SG/MY)
	nonIndonesiaCCDomainRegex = regexp.MustCompile(`(?i)\.(?:co\.uk|org\.uk|gov\.uk|com\.au|net\.au|co\.th|com\.vn|com\.ph)\b`)

	// Singapore/Malaysia markers (allowed ONLY when the role is Remote)
	mySgLocationSignals = []string{
		"singapore", "singapura", "malaysia", "kuala lumpur", "penang", "johor",
	}

	remoteWorkSignals = []string{
		"remote", "wfh", "work from home",
	}

	// Remote country-eligibility & work-authorization restrictions for non-Indonesia regions
	countryEligibilityBlockRegex = regexp.MustCompile(`(?i)\b(?:(?:us|u\.s\.|uk|u\.k\.|eu|canada|canadian|australian?|european|singapore(?:an)?|malaysian?)\s+(?:residents?|citizens?|pr|applicants?|candidates?)\s+only|must\s+(?:be\s+)?(?:based|located|reside|living)\s+in\s+(?:the\s+)?(?:us|u\.s\.|usa|united\s+states|uk|united\s+kingdom|eu|europe|canada|australia|singapore|malaysia)|(?:authorized|eligible)\s+to\s+work\s+in\s+(?:the\s+)?(?:us|u\.s\.|usa|united\s+states|uk|united\s+kingdom|eu|europe|canada|australia)|remotely\s+(?:anywhere\s+)?(?:in|within)\s+(?:the\s+)?(?:us|u\.s\.|usa|united\s+states|uk|united\s+kingdom|eu|europe|canada|australia)|(?:us|est|pst|cet|emea|european)\s+time\s*zones?\s+only)\b`)

	// Tech stacks outside the applicant's CV (C#/.NET, Java/Spring, Ruby/Rails, SAP/Odoo/Salesforce, C++/Swift/COBOL/Delphi)
	excludedStackRegex = regexp.MustCompile(`(?i)(?:^|[\s,/(;])(?:c#|asp\.net(?:\s+core)?|\.net(?:\s+core|\s+framework)?|vb\.net|blazor|spring\s*boot|spring\s*framework|ruby\s+on\s+rails|c\+\+|objective-c)(?:$|[\s,/);.])|\b(?:java|rails|sap|abap|salesforce|odoo|cobol|delphi|swift)\b`)

	// Applicant's own tech stack keywords (used to avoid pre-AI rejection of multi-role posts)
	targetStackKeywords = []string{
		"laravel", "php", "svelte", "react", "next.js", "nextjs",
		"typescript", "javascript", "node.js", "nodejs",
		"python", "fastapi", "golang", "solidity", "foundry", "web3", "blockchain",
	}

	// Known fake/placeholder domains occasionally hallucinated by LLMs
	placeholderEmailDomains = map[string]struct{}{
		"company.com":     {},
		"example.com":     {},
		"example.org":     {},
		"example.net":     {},
		"test.com":        {},
		"domain.com":      {},
		"email.com":       {},
		"perusahaan.com":  {},
		"placeholder.com": {},
		"yoursite.com":    {},
	}

	whitespaceRegex = regexp.MustCompile(`\s+`)
)

// sanitizeEmailAddress trims common wrapper characters/prefixes and validates RFC 5322 address syntax.
func sanitizeEmailAddress(raw string) (string, bool) {
	cleaned := strings.TrimSpace(raw)
	if len(cleaned) >= 7 && strings.EqualFold(cleaned[:7], "mailto:") {
		cleaned = strings.TrimSpace(cleaned[7:])
	}
	cleaned = strings.TrimRight(cleaned, ".,;)")

	addr, err := mail.ParseAddress(cleaned)
	if err != nil {
		return "", false
	}

	email := strings.TrimSpace(addr.Address)
	parts := strings.Split(email, "@")
	if len(parts) != 2 || parts[0] == "" || parts[1] == "" {
		return "", false
	}
	domain := parts[1]
	if !strings.Contains(domain, ".") || strings.HasPrefix(domain, ".") || strings.HasSuffix(domain, ".") || strings.ContainsAny(email, " \t\r\n") {
		return "", false
	}
	return email, true
}

func isPlaceholderEmail(email string) bool {
	parts := strings.Split(strings.ToLower(strings.TrimSpace(email)), "@")
	if len(parts) != 2 {
		return false
	}
	_, blocked := placeholderEmailDomains[parts[1]]
	return blocked
}

func isTruncatedEmailInText(email, rawText string) bool {
	lowerEmail := strings.ToLower(strings.TrimSpace(email))
	lowerText := strings.ToLower(rawText)
	if lowerEmail == "" || lowerText == "" {
		return false
	}
	return strings.Contains(lowerText, lowerEmail+"...") || strings.Contains(lowerText, lowerEmail+"…")
}

// CleanText normalizes whitespace in text.
func CleanText(s string) string {
	return strings.TrimSpace(whitespaceRegex.ReplaceAllString(s, " "))
}

func hasEntryLevelSignal(lowered string) bool {
	for _, sig := range entryLevelSignals {
		if strings.Contains(lowered, sig) {
			return true
		}
	}
	return false
}

func isExcludedBySeniority(trimmedText, lowered string) bool {
	cleanedForEntry := moreThanOneYearRegex.ReplaceAllString(lowered, "")
	if hasEntryLevelSignal(cleanedForEntry) {
		return false
	}
	if moreThanOneYearRegex.MatchString(lowered) || highExpRegex.MatchString(lowered) {
		return true
	}
	headline := strings.SplitN(trimmedText, "\n", 2)[0]
	return seniorHeadlineRegex.MatchString(headline)
}

func hasAnySignal(lowered string, signals []string) bool {
	for _, sig := range signals {
		if strings.Contains(lowered, sig) {
			return true
		}
	}
	return false
}

func hasIndonesiaLocationSignal(lowered string) bool {
	return hasAnySignal(lowered, indonesiaLocationSignals)
}

func isAllowedMySgRemote(lowered string) bool {
	return hasAnySignal(lowered, mySgLocationSignals) && hasAnySignal(lowered, remoteWorkSignals)
}

func isExcludedByLocation(lowered string) bool {
	if countryEligibilityBlockRegex.MatchString(lowered) {
		return true
	}
	if hasIndonesiaLocationSignal(lowered) {
		return false
	}
	if isAllowedMySgRemote(lowered) {
		return false
	}
	return nonIndonesiaLocationRegex.MatchString(lowered)
}

func hasNegativeRole(lowered string) bool {
	for _, neg := range negativeKeywords {
		if strings.Contains(lowered, neg) {
			return true
		}
	}
	return false
}

func hasTargetStack(lowered string) bool {
	for _, kw := range targetStackKeywords {
		if strings.Contains(lowered, kw) {
			return true
		}
	}
	return false
}

// MatchesBlacklist reports whether any blacklisted company or domain token appears in the given texts.
func MatchesBlacklist(blacklist []string, texts ...string) bool {
	if len(blacklist) == 0 {
		return false
	}
	for _, raw := range texts {
		lowered := strings.ToLower(raw)
		if lowered == "" {
			continue
		}
		for _, entry := range blacklist {
			token := strings.ToLower(strings.TrimSpace(entry))
			if token != "" && strings.Contains(lowered, token) {
				return true
			}
		}
	}
	return false
}

// ShouldInspectPost evaluates whether a post should be analyzed by Gemini.
// Returns false to quickly filter out stale, non-ASEAN, overly senior, or irrelevant posts, saving AI quota.
func ShouldInspectPost(post RawPost) bool {
	if !post.PublishedAt.IsZero() && time.Since(post.PublishedAt) > MaxPostAge {
		return false
	}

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

	if isExcludedByLocation(lowered) {
		return false
	}

	// Absolute negative veto on the headline line (e.g. "DevOps Software Engineer" or "C# Developer")
	headlineLower := strings.ToLower(strings.SplitN(trimmedText, "\n", 2)[0])
	if hasNegativeRole(headlineLower) || excludedStackRegex.MatchString(headlineLower) {
		return false
	}

	// Reject excluded stack pre-AI unless it's a multi-role post mentioning a target stack (post-AI gate still enforces strictly)
	isMultiLine := strings.Contains(trimmedText, "\n")
	if excludedStackRegex.MatchString(lowered) && (!isMultiLine || !hasTargetStack(lowered)) {
		return false
	}

	hasPositive := false
	for _, pos := range positiveKeywords {
		if strings.Contains(lowered, pos) {
			hasPositive = true
			break
		}
	}

	hasNegative := hasNegativeRole(lowered)

	// If it has explicitly negative professions and no positive keywords, discard immediately
	if hasNegative && !hasPositive {
		return false
	}

	// If positive keyword matches, inspect
	return hasPositive
}

// ShouldAdmitDiscoveredJob acts as a deterministic post-AI admission gate before saving to the digest store.
// Catches AI false positives for seniority (> 1 year), excluded roles, non-ASEAN locations/domains, and blacklisted companies.
func ShouldAdmitDiscoveredJob(job *gemini.DiscoveredJob, blacklist []string) (bool, string) {
	if job == nil || !job.IsJobAd || !job.IsRelevant || job.ApplyType == gemini.ApplyTypeNone {
		return false, "irrelevant"
	}

	if job.ApplyType == gemini.ApplyTypeEmail {
		cleaned, ok := sanitizeEmailAddress(job.Destination)
		if !ok {
			return false, "invalid_email"
		}
		if isPlaceholderEmail(cleaned) {
			return false, "placeholder_email"
		}
	}

	if MatchesBlacklist(blacklist, job.Company, job.Destination) {
		return false, "blacklisted"
	}

	posLower := strings.ToLower(strings.TrimSpace(job.Position))
	if hasNegativeRole(posLower) {
		return false, "excluded_role"
	}
	if seniorHeadlineRegex.MatchString(job.Position) && !hasEntryLevelSignal(posLower) {
		return false, "seniority_title"
	}

	expText := strings.ToLower(strings.TrimSpace(job.Position + "\n" + job.Notes))
	cleanedExp := moreThanOneYearRegex.ReplaceAllString(expText, "")
	if (moreThanOneYearRegex.MatchString(expText) || highExpRegex.MatchString(expText)) && !hasEntryLevelSignal(cleanedExp) {
		return false, "experience_gt_1y"
	}

	if nonIndonesiaCCDomainRegex.MatchString(job.Destination) {
		return false, "non_indonesia_domain"
	}

	if excludedStackRegex.MatchString(job.Position + "\n" + job.Notes) {
		return false, "excluded_stack"
	}

	locText := strings.ToLower(strings.TrimSpace(job.Notes + "\n" + job.Destination))
	if isExcludedByLocation(locText) {
		return false, "non_indonesia_location"
	}

	return true, ""
}

// ShouldAdmitQueuedJob re-validates an already-persisted QueuedJob against current admission rules.
func ShouldAdmitQueuedJob(job digest.QueuedJob, blacklist []string) bool {
	admitted, _ := ShouldAdmitDiscoveredJob(&gemini.DiscoveredJob{
		IsJobAd:     true,
		IsRelevant:  true,
		Category:    job.Category,
		ApplyType:   job.ApplyType,
		Company:     job.Company,
		Position:    job.Position,
		Destination: job.Destination,
		Notes:       job.Notes,
	}, blacklist)
	return admitted
}
