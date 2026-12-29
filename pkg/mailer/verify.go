package mailer

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/mail"
	"strings"
	"time"
)

const (
	defaultVerifyTimeout = 5 * time.Second
	maxMXHostsToResolve  = 2
)

var (
	// ErrInvalidEmailSyntax indicates malformed address syntax, missing/invalid TLD, or a placeholder domain.
	ErrInvalidEmailSyntax = errors.New("format email tidak valid atau domain placeholder")
	// ErrEmailDomainNotFound indicates the domain does not exist (NXDOMAIN), has Null MX, or has no resolvable MX server.
	ErrEmailDomainNotFound = errors.New("domain email tidak ditemukan atau tidak memiliki mail server (MX)")
	// ErrEmailVerificationTemp indicates a transient DNS failure or timeout while verifying the domain.
	ErrEmailVerificationTemp = errors.New("gagal memverifikasi domain email sementara (DNS timeout/error)")
)

// placeholderEmailDomains lists fake/example domains frequently hallucinated by LLMs.
var placeholderEmailDomains = map[string]struct{}{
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

// EmailResolver abstracts DNS MX and IP lookups for deterministic unit testing.
type EmailResolver interface {
	LookupMX(ctx context.Context, name string) ([]*net.MX, error)
	LookupIPAddr(ctx context.Context, host string) ([]net.IPAddr, error)
}

// IsPermanentEmailError reports whether err represents a permanent, non-deliverable email error.
func IsPermanentEmailError(err error) bool {
	return errors.Is(err, ErrInvalidEmailSyntax) || errors.Is(err, ErrEmailDomainNotFound)
}

// SanitizeEmail trims common wrapper characters/prefixes and validates RFC 5322 syntax and domain/TLD structure.
func SanitizeEmail(raw string) (string, bool) {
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
	if strings.ContainsAny(email, " \t\r\n") {
		return "", false
	}

	domain := parts[1]
	if !isValidDomainStructure(domain) {
		return "", false
	}

	return email, true
}

func isValidDomainStructure(domain string) bool {
	if !strings.Contains(domain, ".") || strings.HasPrefix(domain, ".") || strings.HasSuffix(domain, ".") || strings.Contains(domain, "..") {
		return false
	}
	labels := strings.Split(domain, ".")
	if len(labels) < 2 {
		return false
	}
	for _, label := range labels {
		if label == "" {
			return false
		}
	}
	tld := strings.ToLower(labels[len(labels)-1])
	if len(tld) < 2 {
		return false
	}
	if strings.HasPrefix(tld, "xn--") {
		return len(tld) > 4
	}
	for i := 0; i < len(tld); i++ {
		if tld[i] < 'a' || tld[i] > 'z' {
			return false
		}
	}
	return true
}

// IsPlaceholderEmail reports whether the email belongs to a known placeholder/example domain.
func IsPlaceholderEmail(email string) bool {
	parts := strings.Split(strings.ToLower(strings.TrimSpace(email)), "@")
	if len(parts) != 2 {
		return false
	}
	_, blocked := placeholderEmailDomains[parts[1]]
	return blocked
}

// VerifyEmail sanitizes rawEmail and verifies that its domain has a resolvable, non-null DNS MX record.
func VerifyEmail(ctx context.Context, rawEmail string) (string, error) {
	return VerifyEmailWithResolver(ctx, rawEmail, net.DefaultResolver)
}

// VerifyEmailWithResolver sanitizes rawEmail and verifies DNS MX existence using the provided resolver.
func VerifyEmailWithResolver(ctx context.Context, rawEmail string, resolver EmailResolver) (string, error) {
	cleaned, ok := SanitizeEmail(rawEmail)
	if !ok {
		return "", fmt.Errorf("%w: %q", ErrInvalidEmailSyntax, rawEmail)
	}
	if IsPlaceholderEmail(cleaned) {
		return "", fmt.Errorf("%w: %q", ErrInvalidEmailSyntax, cleaned)
	}

	if resolver == nil {
		resolver = net.DefaultResolver
	}
	if ctx == nil {
		ctx = context.Background()
	}

	lookupCtx, cancel := context.WithTimeout(ctx, defaultVerifyTimeout)
	defer cancel()

	domain := strings.ToLower(strings.Split(cleaned, "@")[1])

	mxRecords, err := resolver.LookupMX(lookupCtx, domain)
	if err != nil {
		var dnsErr *net.DNSError
		if errors.As(err, &dnsErr) && dnsErr.IsNotFound {
			return "", fmt.Errorf("%w: %s", ErrEmailDomainNotFound, domain)
		}
		return "", fmt.Errorf("%w: %s (%v)", ErrEmailVerificationTemp, domain, err)
	}

	var validHosts []string
	for _, mx := range mxRecords {
		if mx == nil {
			continue
		}
		host := strings.TrimSuffix(strings.TrimSpace(mx.Host), ".")
		if host != "" {
			validHosts = append(validHosts, host)
		}
	}

	if len(validHosts) == 0 {
		return "", fmt.Errorf("%w: %s (Null MX)", ErrEmailDomainNotFound, domain)
	}

	checked := 0
	sawTempErr := false
	for _, host := range validHosts {
		if checked >= maxMXHostsToResolve {
			break
		}
		checked++

		ips, ipErr := resolver.LookupIPAddr(lookupCtx, host)
		if ipErr == nil {
			for _, ipAddr := range ips {
				if ipAddr.IP != nil && !ipAddr.IP.IsLoopback() && !ipAddr.IP.IsUnspecified() {
					return cleaned, nil
				}
			}
			continue
		}

		var dnsErr *net.DNSError
		if !errors.As(ipErr, &dnsErr) || !dnsErr.IsNotFound {
			sawTempErr = true
		}
	}

	if sawTempErr {
		return "", fmt.Errorf("%w: gagal resolve MX host untuk %s", ErrEmailVerificationTemp, domain)
	}
	return "", fmt.Errorf("%w: MX host untuk %s tidak dapat di-resolve", ErrEmailDomainNotFound, domain)
}
