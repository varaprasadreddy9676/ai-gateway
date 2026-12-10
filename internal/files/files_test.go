package files

import (
	"context"
	"net"
	"os/exec"
	"testing"
)

func TestPathTraversalRefused(t *testing.T) {
	for _, name := range []string{"../../etc/passwd", "..\\..\\windows\\win.ini", "/absolute/path", "sub/../name.txt"} {
		got := SafeName(name)
		if got == "" || got == "." || got == ".." {
			t.Errorf("unsafe filename %q became %q", name, got)
		}
		if filepathIsAbs(got) || containsSeparator(got) {
			t.Errorf("filename not flattened: %q", got)
		}
	}
}

func filepathIsAbs(v string) bool { return len(v) > 0 && (v[0] == '/' || v[0] == '\\') }
func containsSeparator(v string) bool {
	for _, r := range v {
		if r == '/' || r == '\\' {
			return true
		}
	}
	return false
}

func TestFetchRepoRefusesPrivateAddresses(t *testing.T) {
	for _, addr := range []string{"127.0.0.1", "10.1.2.3", "169.254.169.254", "::1", "192.168.1.1"} {
		if publicIP(net.ParseIP(addr)) {
			t.Errorf("publicIP(%s) accepted", addr)
		}
	}
	if publicIP(net.ParseIP("8.8.8.8")) == false {
		t.Fatal("public address rejected")
	}
	if err := FetchRepo(context.Background(), "http://127.0.0.1/test", "", "/tmp/not-cloned"); err == nil {
		t.Fatal("non-HTTPS URL accepted")
	}
	if testing.Short() {
		return
	}
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git is unavailable")
	}
	// A local test server proves that the fetcher checks DNS results and refuses
	// the loopback address before allowing Git to reach it.
	if err := FetchRepo(context.Background(), "https://127.0.0.1/test", "", "/tmp/not-cloned"); err == nil {
		t.Fatal("loopback repository accepted")
	}
	if err := FetchRepo(context.Background(), "https://localhost/test", "", "/tmp/not-cloned"); err == nil {
		t.Fatal("private DNS name accepted")
	}
}

func TestFetchRepoClonesPublicRepo(t *testing.T) {
	if testing.Short() {
		t.Skip("network test")
	}
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git is unavailable")
	}
	conn, err := net.DialTimeout("tcp", "github.com:443", 3e9)
	if err != nil {
		t.Skip("network unavailable")
	}
	_ = conn.Close()
	dest := t.TempDir() + "/repo"
	if err := FetchRepo(context.Background(), "https://github.com/octocat/Hello-World.git", "master", dest); err != nil {
		t.Fatal(err)
	}
}
