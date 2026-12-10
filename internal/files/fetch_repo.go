package files

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync/atomic"
	"time"
)

const repoDownloadLimit int64 = 500 << 20
const repoTimeout = 120 * time.Second

// FetchRepo shallow-clones an HTTPS repository without submodules. All outbound
// connections pass through a CONNECT proxy that resolves once, rejects any
// non-public answer, and dials the checked address directly.
func FetchRepo(ctx context.Context, rawURL, ref, dest string) error {
	u, err := url.Parse(rawURL)
	if err != nil || u.Scheme != "https" || u.Hostname() == "" || u.User != nil || u.Opaque != "" {
		return errors.New("repository URL must be an HTTPS URL without credentials")
	}
	if strings.ContainsAny(ref, "\x00\r\n") || strings.HasPrefix(ref, "-") {
		return errors.New("invalid repository ref")
	}
	if dest == "" {
		return errors.New("repository destination is required")
	}
	if _, err := os.Lstat(dest); err == nil {
		return errors.New("repository destination already exists")
	} else if !errors.Is(err, os.ErrNotExist) {
		return err
	}
	stageRoot, err := os.MkdirTemp(filepath.Dir(dest), ".gw-repo-*")
	if err != nil {
		return err
	}
	defer os.RemoveAll(stageRoot)
	cloneDest := filepath.Join(stageRoot, "repo")
	ctx, cancel := context.WithTimeout(ctx, repoTimeout)
	defer cancel()
	proxy, err := newCheckedProxy(ctx)
	if err != nil {
		return err
	}
	defer proxy.Close()
	proxyURL := "http://" + proxy.Addr().String()
	args := []string{"-c", "http.proxy=" + proxyURL, "clone", "--depth", "1", "--no-recurse-submodules", "--single-branch"}
	if ref != "" {
		args = append(args, "--branch", ref)
	}
	args = append(args, "--", rawURL, cloneDest)
	cmd := exec.CommandContext(ctx, "git", args...)
	cmd.Env = append(os.Environ(), "GIT_TERMINAL_PROMPT=0", "GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL="+os.DevNull, "GIT_SUBMODULES=0")
	if output, err := cmd.CombinedOutput(); err != nil {
		if errors.Is(ctx.Err(), context.DeadlineExceeded) {
			return fmt.Errorf("repository clone exceeded %s", repoTimeout)
		}
		return fmt.Errorf("repository clone failed: %w: %s", err, strings.TrimSpace(string(output)))
	}
	var size int64
	err = filepath.WalkDir(cloneDest, func(path string, entry os.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		info, err := os.Lstat(path)
		if err != nil {
			return err
		}
		if info.Mode()&os.ModeSymlink != 0 {
			return errors.New("repository contains a symlink")
		}
		if info.Mode().IsRegular() {
			size += info.Size()
			if size > repoDownloadLimit {
				return errors.New("repository exceeds 500 MB limit")
			}
		}
		return nil
	})
	if err != nil {
		return err
	}
	if err = os.Rename(cloneDest, dest); err != nil {
		return fmt.Errorf("repository destination could not be installed: %w", err)
	}
	return nil
}

type checkedProxy struct {
	ln   net.Listener
	max  int64
	used atomic.Int64
	ctx  context.Context
}

func newCheckedProxy(ctx context.Context) (*checkedProxy, error) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return nil, err
	}
	p := &checkedProxy{ln: ln, max: repoDownloadLimit, ctx: ctx}
	go func() {
		for {
			c, e := ln.Accept()
			if e != nil {
				return
			}
			go p.handle(c)
		}
	}()
	go func() { <-ctx.Done(); _ = ln.Close() }()
	return p, nil
}

func (p *checkedProxy) Addr() net.Addr { return p.ln.Addr() }
func (p *checkedProxy) Close() error   { return p.ln.Close() }

func (p *checkedProxy) handle(client net.Conn) {
	defer client.Close()
	_ = client.SetDeadline(time.Now().Add(20 * time.Second))
	var line string
	buf := make([]byte, 1)
	for len(line) < 4096 {
		if _, err := io.ReadFull(client, buf); err != nil {
			return
		}
		line += string(buf)
		if strings.HasSuffix(line, "\r\n") {
			break
		}
	}
	parts := strings.Fields(line)
	if len(parts) != 3 || parts[0] != "CONNECT" || !strings.HasPrefix(parts[2], "HTTP/") {
		_, _ = io.WriteString(client, "HTTP/1.1 403 Forbidden\r\n\r\n")
		return
	}
	host, port, err := net.SplitHostPort(parts[1])
	if err != nil {
		_, _ = io.WriteString(client, "HTTP/1.1 400 Bad Request\r\n\r\n")
		return
	}
	n, err := strconv.Atoi(port)
	if err != nil || n < 1 || n > 65535 {
		_, _ = io.WriteString(client, "HTTP/1.1 403 Forbidden\r\n\r\n")
		return
	}
	// Consume the remaining CONNECT headers without buffering beyond the header
	// boundary, so the first TLS bytes remain available for the upstream socket.
	for i := 0; i < 64; i++ {
		var header string
		for len(header) < 4096 {
			if _, err := io.ReadFull(client, buf); err != nil {
				return
			}
			header += string(buf)
			if strings.HasSuffix(header, "\r\n") {
				break
			}
		}
		if header == "\r\n" {
			break
		}
		if i == 63 {
			return
		}
	}
	addresses, err := net.DefaultResolver.LookupIPAddr(p.ctx, host)
	if err != nil || len(addresses) == 0 {
		_, _ = io.WriteString(client, "HTTP/1.1 502 Bad Gateway\r\n\r\n")
		return
	}
	ips := make([]net.IP, 0, len(addresses))
	for _, addr := range addresses {
		ip := addr.IP
		if !publicIP(ip) {
			_, _ = io.WriteString(client, "HTTP/1.1 403 Forbidden\r\n\r\n")
			return
		}
		ips = append(ips, ip)
	}
	remote, err := net.DialTimeout("tcp", net.JoinHostPort(ips[0].String(), port), 10*time.Second)
	if err != nil {
		_, _ = io.WriteString(client, "HTTP/1.1 502 Bad Gateway\r\n\r\n")
		return
	}
	defer remote.Close()
	_, _ = io.WriteString(client, "HTTP/1.1 200 Connection Established\r\n\r\n")
	_ = client.SetDeadline(time.Time{})
	_ = remote.SetDeadline(time.Time{})
	finished := make(chan struct{}, 2)
	go func() { p.copyLimited(remote, client); finished <- struct{}{} }()
	go func() { p.copyLimited(client, remote); finished <- struct{}{} }()
	<-finished
}

func (p *checkedProxy) copyLimited(dst, src net.Conn) {
	buf := make([]byte, 32<<10)
	for {
		n, err := src.Read(buf)
		if n > 0 {
			total := p.used.Add(int64(n))
			if total > p.max {
				return
			}
			if _, e := dst.Write(buf[:n]); e != nil {
				return
			}
		}
		if err != nil {
			return
		}
	}
}

func publicIP(ip net.IP) bool {
	if ip == nil || ip.IsLoopback() || ip.IsPrivate() || ip.IsLinkLocalUnicast() || ip.IsLinkLocalMulticast() || ip.IsUnspecified() || ip.IsMulticast() || !ip.IsGlobalUnicast() {
		return false
	}
	blocked := []string{"100.64.0.0/10", "192.0.0.0/24", "198.18.0.0/15", "192.88.99.0/24", "240.0.0.0/4"}
	for _, cidr := range blocked {
		_, n, _ := net.ParseCIDR(cidr)
		if n.Contains(ip) {
			return false
		}
	}
	return true
}
