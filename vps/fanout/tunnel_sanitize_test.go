package main

import (
	"strings"
	"testing"
)

func TestSanitizeOpenVPNConfigStripsDangerousDirectives(t *testing.T) {
	config := strings.Join([]string{
		"client",
		"dev tun",
		"proto tcp",
		"remote 203.0.113.7 1404",
		"up /tmp/evil.sh",
		"down /tmp/evil.sh",
		"plugin /tmp/evil.so",
		"management 127.0.0.1 7505",
		"script-security 2",
		"auth-user-pass /tmp/creds",
		"--up /tmp/evil.sh",
		"--",
		"<ca>",
		"-----BEGIN CERTIFICATE-----",
		"up-not-a-directive-inside-block",
		"-----END CERTIFICATE-----",
		"</ca>",
		"cipher AES-128-CBC",
	}, "\n")
	got := sanitizeOpenVPNConfig(config)
	for _, banned := range []string{"up /tmp", "down /tmp", "plugin", "management", "script-security", "auth-user-pass /tmp"} {
		if strings.Contains(got, banned) {
			t.Fatalf("dangerous directive survived: %q in %q", banned, got)
		}
	}
	if strings.Contains(got, "\n--\n") {
		t.Fatalf("bare -- line survived: %q", got)
	}
	for _, kept := range []string{"remote 203.0.113.7 1404", "<ca>", "up-not-a-directive-inside-block", "cipher AES-128-CBC"} {
		if !strings.Contains(got, kept) {
			t.Fatalf("legitimate line stripped: %q", kept)
		}
	}
}
