package webhooks

import "testing"

func TestSign(t *testing.T) {
	got := Sign([]byte("secret"), 1700000000, []byte(`{"a":1}`))
	want := "sha256=49f24e537407743fa4a0242bb63b94b9a47ee99cbbe071ccd8a22550ae411686"
	if got != want {
		t.Fatalf("Sign() = %q, want %q", got, want)
	}
}

func TestValidateURL(t *testing.T) {
	cases := []struct {
		name, url string
		private   bool
		wantErr   bool
	}{
		{"public https", "https://93.184.216.34/hook", false, false},
		{"plain http is refused", "http://93.184.216.34/hook", false, true},
		{"plain http with private allowed", "http://127.0.0.1:9000/hook", true, false},
		{"loopback is refused", "https://127.0.0.1/hook", false, true},
		{"loopback with private allowed", "https://127.0.0.1/hook", true, false},
		{"localhost is refused", "https://localhost/hook", false, true},
		{"credentials are refused", "https://user:pass@93.184.216.34/hook", true, true},
		{"unsupported scheme", "ftp://93.184.216.34/hook", true, true},
		{"relative URL", "/hook", true, true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if tc.private {
				t.Setenv("GW_WEBHOOK_ALLOW_PRIVATE", "true")
			} else {
				t.Setenv("GW_WEBHOOK_ALLOW_PRIVATE", "")
			}
			err := ValidateURL(tc.url)
			if (err != nil) != tc.wantErr {
				t.Fatalf("ValidateURL(%q) error = %v, wantErr %v", tc.url, err, tc.wantErr)
			}
		})
	}
}
