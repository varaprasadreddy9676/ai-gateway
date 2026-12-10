package logins

import "testing"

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
