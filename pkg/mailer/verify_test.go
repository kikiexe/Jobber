package mailer

import (
	"context"
	"errors"
	"net"
	"testing"
)

type stubResolver struct {
	mxByDomain map[string][]*net.MX
	mxErr      map[string]error
	ipByHost   map[string][]net.IPAddr
	ipErr      map[string]error
}

func (s *stubResolver) LookupMX(_ context.Context, name string) ([]*net.MX, error) {
	if err, ok := s.mxErr[name]; ok {
		return nil, err
	}
	if mxs, ok := s.mxByDomain[name]; ok {
		return mxs, nil
	}
	return nil, &net.DNSError{Err: "no such host", Name: name, IsNotFound: true}
}

func (s *stubResolver) LookupIPAddr(_ context.Context, host string) ([]net.IPAddr, error) {
	if err, ok := s.ipErr[host]; ok {
		return nil, err
	}
	if ips, ok := s.ipByHost[host]; ok {
		return ips, nil
	}
	return nil, &net.DNSError{Err: "no such host", Name: host, IsNotFound: true}
}

func TestSanitizeEmail(t *testing.T) {
	cases := []struct {
		input string
		want  string
		ok    bool
	}{
		{"hr@acme.co.id", "hr@acme.co.id", true},
		{"  mailto:hr@acme.co.id. ", "hr@acme.co.id", true},
		{"HR Team <recruitment@tech.id>", "recruitment@tech.id", true},
		{"hr@company.c", "", false},
		{"hr@company.123", "", false},
		{"hr@company..com", "", false},
		{"hr@localhost", "", false},
		{"not-an-email", "", false},
		{"", "", false},
	}

	for _, tc := range cases {
		got, ok := SanitizeEmail(tc.input)
		if ok != tc.ok || got != tc.want {
			t.Errorf("SanitizeEmail(%q) = (%q, %v), want (%q, %v)", tc.input, got, ok, tc.want, tc.ok)
		}
	}
}

func TestVerifyEmailWithResolver(t *testing.T) {
	resolver := &stubResolver{
		mxByDomain: map[string][]*net.MX{
			"valid.co.id":   {{Host: "mail.valid.co.id.", Pref: 10}},
			"nullmx.co.id":  {{Host: ".", Pref: 0}},
			"sinkhole.id":   {{Host: "localhost.sinkhole.id.", Pref: 10}},
			"deadmx.co.id":  {{Host: "missing.deadmx.co.id.", Pref: 10}},
			"tempip.co.id":  {{Host: "mail.tempip.co.id.", Pref: 10}},
		},
		mxErr: map[string]error{
			"pinetop.co.id": &net.DNSError{Err: "no such host", Name: "pinetop.co.id", IsNotFound: true},
			"timeout.co.id": &net.DNSError{Err: "i/o timeout", Name: "timeout.co.id", IsTimeout: true, IsTemporary: true},
		},
		ipByHost: map[string][]net.IPAddr{
			"mail.valid.co.id":      {{IP: net.ParseIP("203.0.113.10")}},
			"localhost.sinkhole.id": {{IP: net.ParseIP("127.0.0.1")}},
		},
		ipErr: map[string]error{
			"missing.deadmx.co.id": &net.DNSError{Err: "no such host", Name: "missing.deadmx.co.id", IsNotFound: true},
			"mail.tempip.co.id":    &net.DNSError{Err: "i/o timeout", Name: "mail.tempip.co.id", IsTimeout: true, IsTemporary: true},
		},
	}

	cases := []struct {
		name          string
		input         string
		wantEmail     string
		wantErr       error
		wantPermanent bool
	}{
		{
			name:      "valid domain with resolvable MX",
			input:     "mailto:hrd@valid.co.id.",
			wantEmail: "hrd@valid.co.id",
		},
		{
			name:          "NXDOMAIN pinetop.co.id",
			input:         "hrd@pinetop.co.id",
			wantErr:       ErrEmailDomainNotFound,
			wantPermanent: true,
		},
		{
			name:          "RFC 7505 Null MX",
			input:         "hrd@nullmx.co.id",
			wantErr:       ErrEmailDomainNotFound,
			wantPermanent: true,
		},
		{
			name:          "MX resolving to loopback IP",
			input:         "hrd@sinkhole.id",
			wantErr:       ErrEmailDomainNotFound,
			wantPermanent: true,
		},
		{
			name:          "MX host does not resolve",
			input:         "hrd@deadmx.co.id",
			wantErr:       ErrEmailDomainNotFound,
			wantPermanent: true,
		},
		{
			name:          "placeholder domain blocked before DNS",
			input:         "hr@company.com",
			wantErr:       ErrInvalidEmailSyntax,
			wantPermanent: true,
		},
		{
			name:          "temporary DNS timeout on MX lookup",
			input:         "hrd@timeout.co.id",
			wantErr:       ErrEmailVerificationTemp,
			wantPermanent: false,
		},
		{
			name:          "temporary DNS timeout on MX host IP lookup",
			input:         "hrd@tempip.co.id",
			wantErr:       ErrEmailVerificationTemp,
			wantPermanent: false,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, err := VerifyEmailWithResolver(context.Background(), tc.input, resolver)
			if tc.wantErr == nil {
				if err != nil {
					t.Fatalf("expected nil error, got %v", err)
				}
				if got != tc.wantEmail {
					t.Errorf("got email %q, want %q", got, tc.wantEmail)
				}
				return
			}
			if !errors.Is(err, tc.wantErr) {
				t.Fatalf("expected error %v, got %v", tc.wantErr, err)
			}
			if IsPermanentEmailError(err) != tc.wantPermanent {
				t.Errorf("IsPermanentEmailError(%v) = %v, want %v", err, IsPermanentEmailError(err), tc.wantPermanent)
			}
		})
	}
}

func TestSMTPMailerRejectsInvalidEmailBeforeDial(t *testing.T) {
	m := NewSMTPMailer("127.0.0.1", 1, "sender@example.com", "secret", "Sender")
	err := m.SendEmail("not-an-email", "Subject", "Body")
	if !errors.Is(err, ErrInvalidEmailSyntax) {
		t.Fatalf("expected ErrInvalidEmailSyntax before SMTP dial, got %v", err)
	}
}
