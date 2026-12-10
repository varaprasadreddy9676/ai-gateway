package logins

import (
	"strings"
	"testing"
)

// TestParseRealCodexDeviceOutput uses the lines Codex 0.175.0 printed in a real device login (colour codes included).
func TestParseRealCodexDeviceOutput(t *testing.T) {
	lines := []string{
		"Follow these steps to sign in with ChatGPT using device code authorization:",
		"1. Open this link in your browser and sign in to your account",
		"   \x1b[94mhttps://auth.openai.com/codex/device\x1b[0m",
		"2. Enter this one-time code \x1b[90m(expires in 15 minutes)\x1b[0m",
		"   \x1b[94mTK9C-ENMX9\x1b[0m",
		"\x1b[90mContinue only if you started this login in Codex. If a website or another person gave you this code, cancel.\x1b[0m",
	}
	var url, code string
	for _, l := range lines {
		l = stripANSI(l)
		if u := loginURL(l); u != nil && url == "" {
			url = *u
		}
		if c := loginCode(l); c != nil && code == "" {
			code = *c
		}
	}
	if url != "https://auth.openai.com/codex/device" || code != "TK9C-ENMX9" {
		t.Fatalf("url=%q code=%q", url, code)
	}
}

func TestParseClaudeHyperlinkOutput(t *testing.T) {
	link := "https://claude.ai/oauth/authorize?code=true&client_id=abc"
	raw := "Opening browser to sign in…\r\nIf the browser didn't open, visit:\r\n\x1b]8;;" + link + "\x1b\\" + link + "\x1b]8;;\x1b\\\r\n"
	clean := stripANSI(raw)
	if strings.Contains(clean, "\x1b") || strings.Contains(clean, "]8;;") {
		t.Fatalf("escape codes left: %q", clean)
	}
	if got := loginURLRE.FindString(clean); got != link {
		t.Fatalf("url = %q, want %q", got, link)
	}
}

func TestLoginURLKeepsLongStateButHidesSecrets(t *testing.T) {
	link := "https://claude.ai/oauth/authorize?z-26eYpgbcFFA1PHVdBkWrzG9tzBJpvYYfP_tYP2iHXo4"
	if got := loginURL("visit: " + link); got == nil || *got != link {
		t.Fatalf("sign-in link changed: %v", got)
	}
	got := loginURL("https://example.test/cb?state=abc&code=secret-auth-code")
	if got == nil || strings.Contains(*got, "secret-auth-code") {
		t.Fatalf("auth code kept in link: %v", got)
	}
}
