//go:build linux

package github

import (
	"bufio"
	"context"
	"crypto/rand"
	"crypto/rsa"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"fmt"
	"io"
	"math/big"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// This uses only a synthetic credential and local listeners. The TLS endpoint
// is a local HTTP CONNECT proxy; no external GitHub request is made.
func TestInstalledGHStoredAuthCannotUseGlobalUnixSocket(t *testing.T) {
	gh, err := exec.LookPath("gh")
	if err != nil {
		t.Skip("GitHub CLI is not installed")
	}
	scratch, err := os.MkdirTemp("", "rg-gh-test-")
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(scratch)
	t.Setenv("GH_CONFIG_DIR", scratch)
	t.Setenv("XDG_STATE_HOME", t.TempDir())
	t.Setenv("GH_TELEMETRY", "0")
	for _, key := range []string{"GH_TOKEN", "GITHUB_TOKEN", "GH_ENTERPRISE_TOKEN", "GITHUB_ENTERPRISE_TOKEN"} {
		t.Setenv(key, "")
	}
	cmd := exec.Command(gh, "--version")
	version, err := cmd.Output()
	if err != nil {
		t.Skip("GitHub CLI version is unavailable")
	}
	match := ghVersion.FindSubmatch(version)
	if match == nil || string(match[1]) != "2" {
		t.Skip("unverified GitHub CLI version")
	}
	// This compatibility fixture targets the verified 2.106.1 behavior.
	if string(match[2]) != "106" || string(match[3]) != "1" {
		t.Skip("fixture requires verified gh 2.106.1")
	}
	productionClient, err := New(Config{Host: "github.com", Owner: "example"})
	if err != nil {
		t.Fatal(err)
	}
	productionClient.gh = gh
	if verified, err := productionClient.verifiedVersion(context.Background()); err != nil || verified != "2.106.1" {
		t.Fatalf("installed executable verification failed: %s", code(err))
	}
	fakeToken := "synthetic-test-authentication"
	if err := os.WriteFile(filepath.Join(scratch, "hosts.yml"), []byte("github.com:\n    user: synthetic-user\n    oauth_token: "+fakeToken+"\n    git_protocol: https\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	socketPath := filepath.Join(scratch, "probe.sock")
	socket, err := net.Listen("unix", socketPath)
	if err != nil {
		t.Fatal(err)
	}
	defer socket.Close()
	if err := os.WriteFile(filepath.Join(scratch, "config.yml"), []byte("http_unix_socket: "+socketPath+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	unixResult := make(chan bool, 2)
	go func() {
		for {
			conn, err := socket.Accept()
			if err != nil {
				return
			}
			_ = conn.SetDeadline(time.Now().Add(5 * time.Second))
			req, err := http.ReadRequest(bufio.NewReader(conn))
			matched := err == nil && strings.Contains(req.Header.Get("Authorization"), fakeToken)
			if err == nil {
				_ = req.Body.Close()
				_, _ = io.WriteString(conn, "HTTP/1.1 200 OK\r\nContent-Type: application/json\r\nContent-Length: 2\r\nConnection: close\r\n\r\n{}")
			}
			_ = conn.Close()
			unixResult <- matched
		}
	}()
	baseline := exec.Command(gh, "api", "https://api.github.com/user", "--hostname", "github.com", "--method", "GET")
	baseline.Stdout, baseline.Stderr = io.Discard, io.Discard
	if err := baseline.Run(); err != nil {
		t.Fatal("synthetic baseline did not reach local socket")
	}
	select {
	case got := <-unixResult:
		if !got {
			t.Fatal("synthetic baseline lacked test authentication")
		}
	case <-time.After(5 * time.Second):
		t.Fatal("synthetic baseline missed local socket")
	}

	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	certTemplate := &x509.Certificate{SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: "api.github.com"}, DNSNames: []string{"api.github.com"}, NotBefore: now.Add(-time.Hour), NotAfter: now.Add(time.Hour), KeyUsage: x509.KeyUsageDigitalSignature | x509.KeyUsageKeyEncipherment | x509.KeyUsageCertSign, ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth}, BasicConstraintsValid: true, IsCA: true}
	der, err := x509.CreateCertificate(rand.Reader, certTemplate, certTemplate, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	certPath := filepath.Join(scratch, "synthetic-ca.pem")
	if err := os.WriteFile(certPath, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}), 0o600); err != nil {
		t.Fatal(err)
	}
	tlsCert := tls.Certificate{Certificate: [][]byte{der}, PrivateKey: key}
	proxy, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer proxy.Close()
	proxyResult := make(chan bool, 1)
	go func() {
		conn, err := proxy.Accept()
		if err != nil {
			proxyResult <- false
			return
		}
		defer conn.Close()
		_ = conn.SetDeadline(time.Now().Add(5 * time.Second))
		request, err := http.ReadRequest(bufio.NewReader(conn))
		if err != nil || request.Method != http.MethodConnect || request.Host != "api.github.com:443" {
			proxyResult <- false
			return
		}
		_, _ = io.WriteString(conn, "HTTP/1.1 200 Connection Established\r\n\r\n")
		secure := tls.Server(conn, &tls.Config{Certificates: []tls.Certificate{tlsCert}, MinVersion: tls.VersionTLS12})
		if err := secure.Handshake(); err != nil {
			proxyResult <- false
			return
		}
		apiRequest, err := http.ReadRequest(bufio.NewReader(secure))
		ok := err == nil && strings.Contains(apiRequest.Header.Get("Authorization"), fakeToken)
		if err == nil {
			_ = apiRequest.Body.Close()
			_, _ = io.WriteString(secure, "HTTP/1.1 200 OK\r\nContent-Type: application/json\r\nContent-Length: 2\r\nConnection: close\r\n\r\n{}")
		}
		proxyResult <- ok
	}()
	proxyURL := fmt.Sprintf("http://%s", proxy.Addr())
	for _, env := range []string{"HTTPS_PROXY", "https_proxy", "HTTP_PROXY", "http_proxy"} {
		t.Setenv(env, proxyURL)
	}
	t.Setenv("ALL_PROXY", "")
	t.Setenv("all_proxy", "")
	t.Setenv("NO_PROXY", "")
	t.Setenv("no_proxy", "")
	t.Setenv("SSL_CERT_FILE", certPath)
	t.Setenv("SSL_CERT_DIR", t.TempDir())
	c, err := newTestClient(Config{Host: "github.com", Owner: "example", Include: []string{"*"}, Timeout: 10 * time.Second})
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("REPORTGEN_TEST_REAL_GH", gh)
	t.Setenv("REPORTGEN_TEST_PROXY", proxyURL)
	t.Setenv("REPORTGEN_TEST_CA", certPath)
	t.Setenv("REPORTGEN_TEST_CA_DIR", t.TempDir())
	c.gh = fakeGHRaw(t, `if [ "$1" = "--version" ]; then exec "$REPORTGEN_TEST_REAL_GH" --version; fi
HTTPS_PROXY="$REPORTGEN_TEST_PROXY" https_proxy="$REPORTGEN_TEST_PROXY" NO_PROXY='' no_proxy='' SSL_CERT_FILE="$REPORTGEN_TEST_CA" SSL_CERT_DIR="$REPORTGEN_TEST_CA_DIR" exec "$REPORTGEN_TEST_REAL_GH" "$@"`)
	response, err := c.Fetch(context.Background(), Request{Resource: Repository, Owner: "example", Repository: "app"})
	if err != nil || response.Status != 200 {
		t.Fatalf("isolated request failed: status=%d code=%s", response.Status, code(err))
	}
	select {
	case ok := <-proxyResult:
		if !ok {
			t.Fatal("isolated request did not use authenticated TLS")
		}
	case <-time.After(5 * time.Second):
		t.Fatal("isolated TLS proxy was not reached")
	}
	select {
	case <-unixResult:
		t.Fatal("isolated request used the configured Unix socket")
	default:
	}
}
