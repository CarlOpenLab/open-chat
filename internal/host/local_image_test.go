package host

import (
	"bytes"
	"errors"
	"io"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/fstest"
)

// 1x1 transparent PNG.
var testPNGBytes = []byte{
	0x89, 0x50, 0x4e, 0x47, 0x0d, 0x0a, 0x1a, 0x0a,
	0x00, 0x00, 0x00, 0x0d, 0x49, 0x48, 0x44, 0x52,
	0x00, 0x00, 0x00, 0x01, 0x00, 0x00, 0x00, 0x01,
	0x08, 0x06, 0x00, 0x00, 0x00, 0x1f, 0x15, 0xc4,
	0x89, 0x00, 0x00, 0x00, 0x0a, 0x49, 0x44, 0x41,
	0x54, 0x78, 0x9c, 0x63, 0x00, 0x01, 0x00, 0x00,
	0x05, 0x00, 0x01, 0x0d, 0x0a, 0x2d, 0xb4, 0x00,
	0x00, 0x00, 0x00, 0x49, 0x45, 0x4e, 0x44, 0xae,
	0x42, 0x60, 0x82,
}

func TestResolveLocalImagePathVariants(t *testing.T) {
	outsideDir := t.TempDir()
	cwd := t.TempDir()
	homeDir := t.TempDir()
	t.Setenv("HOME", homeDir)

	imgPath := filepath.Join(outsideDir, "product-blogger-筛选 1.png")
	if err := os.WriteFile(imgPath, testPNGBytes, 0o644); err != nil {
		t.Fatal(err)
	}

	homeImg := filepath.Join(homeDir, "Desktop", "shot.png")
	if err := os.MkdirAll(filepath.Dir(homeImg), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(homeImg, testPNGBytes, 0o644); err != nil {
		t.Fatal(err)
	}

	relImg := filepath.Join(cwd, "out", "rel.png")
	if err := os.MkdirAll(filepath.Dir(relImg), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(relImg, testPNGBytes, 0o644); err != nil {
		t.Fatal(err)
	}

	extlessImg := filepath.Join(outsideDir, "screenshot-no-ext")
	if err := os.WriteFile(extlessImg, testPNGBytes, 0o644); err != nil {
		t.Fatal(err)
	}

	slashed := filepath.ToSlash(imgPath)
	cases := []struct {
		name string
		cwd  string
		src  string
		want string
	}{
		{"absolute outside cwd", cwd, slashed, imgPath},
		{"file URL with escaped space and CJK", cwd, "file://" + (&url.URL{Path: slashed}).EscapedPath(), imgPath},
		{"file URL localhost", cwd, "file://localhost" + (&url.URL{Path: slashed}).EscapedPath(), imgPath},
		{"percent-encoded plain path", cwd, (&url.URL{Path: slashed}).EscapedPath(), imgPath},
		{"angle bracket wrapped", cwd, "<" + slashed + ">", imgPath},
		{"tilde expansion", cwd, "~/Desktop/shot.png", homeImg},
		{"relative to cwd", cwd, "./out/rel.png", relImg},
		{"relative parent traversal", filepath.Join(cwd, "sub"), "../out/rel.png", relImg},
		{"extensionless sniffed PNG", cwd, filepath.ToSlash(extlessImg), extlessImg},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, info, ct, err := resolveLocalImagePath(tc.cwd, tc.src)
			if err != nil {
				t.Fatalf("resolveLocalImagePath(%q, %q): %v", tc.cwd, tc.src, err)
			}
			if got != tc.want {
				t.Fatalf("got path %q, want %q", got, tc.want)
			}
			if ct != "image/png" || info.Size() != int64(len(testPNGBytes)) {
				t.Fatalf("got ct=%q size=%d", ct, info.Size())
			}
		})
	}

	t.Run("raw file URL with literal hash filename", func(t *testing.T) {
		hashImg := filepath.Join(outsideDir, "a#1.png")
		if err := os.WriteFile(hashImg, testPNGBytes, 0o644); err != nil {
			t.Fatal(err)
		}
		got, _, _, err := resolveLocalImagePath(cwd, "file://"+filepath.ToSlash(hashImg))
		if err != nil || got != hashImg {
			t.Fatalf("got %q err=%v, want %q", got, err, hashImg)
		}
	})
}

func TestResolveLocalImagePathRejections(t *testing.T) {
	dir := t.TempDir()
	secret := filepath.Join(dir, ".env")
	if err := os.WriteFile(secret, []byte("SECRET=1"), 0o644); err != nil {
		t.Fatal(err)
	}
	notes := filepath.Join(dir, "notes.txt")
	if err := os.WriteFile(notes, []byte("plain text"), 0o644); err != nil {
		t.Fatal(err)
	}

	// notes.txt fails MIME check.
	if _, _, _, err := resolveLocalImagePath(dir, "notes.txt"); !errors.Is(err, errLocalImageBadType) {
		t.Fatalf("notes.txt: expected errLocalImageBadType, got %v", err)
	}
	// .env fails MIME check.
	if _, _, _, err := resolveLocalImagePath(dir, ".env"); !errors.Is(err, errLocalImageBadType) {
		t.Fatalf(".env: expected errLocalImageBadType, got %v", err)
	}
	// Remote URL must never be fetched by local endpoint (SSRF guard).
	if _, _, _, err := resolveLocalImagePath(dir, "https://example.com/a.png"); !errors.Is(err, errLocalImageNotFound) {
		t.Fatalf("https URL: expected not found, got %v", err)
	}
	if _, _, _, err := resolveLocalImagePath(dir, "data:image/png;base64,AAAA"); !errors.Is(err, errLocalImageNotFound) {
		t.Fatalf("data URL: expected not found, got %v", err)
	}
	// Directory must not be served.
	if _, _, _, err := resolveLocalImagePath("", dir); !errors.Is(err, errLocalImageNotFound) {
		t.Fatalf("directory: expected not found, got %v", err)
	}
	// Relative path without cwd must not resolve.
	pngPath := filepath.Join(dir, "rel.png")
	if err := os.WriteFile(pngPath, testPNGBytes, 0o644); err != nil {
		t.Fatal(err)
	}
	if _, _, _, err := resolveLocalImagePath("", "rel.png"); !errors.Is(err, errLocalImageNotFound) {
		t.Fatalf("relative without cwd: expected not found, got %v", err)
	}
	// Missing file.
	if _, _, _, err := resolveLocalImagePath(dir, "missing.png"); !errors.Is(err, errLocalImageNotFound) {
		t.Fatalf("missing: expected not found, got %v", err)
	}
	// Mismatched extension that still sniffs as PNG is safe and allowed.
	realPNGNamedDat := filepath.Join(dir, "blob.dat")
	if err := os.WriteFile(realPNGNamedDat, testPNGBytes, 0o644); err != nil {
		t.Fatal(err)
	}
	if _, _, ct, err := resolveLocalImagePath(dir, "blob.dat"); err != nil || ct != "image/png" {
		t.Fatalf("blob.dat with PNG bytes: ct=%q err=%v", ct, err)
	}
}

func TestLocalImageHTTPServingWebAndDesktopModes(t *testing.T) {
	dir := t.TempDir()
	imgPath := filepath.Join(dir, "图 片.png")
	if err := os.WriteFile(imgPath, testPNGBytes, 0o644); err != nil {
		t.Fatal(err)
	}

	// 1. Desktop mode: loopback file server with random token.
	deskHost := &Host{opts: Options{Mode: "desktop"}}
	t.Cleanup(deskHost.closeFileServer)
	info, err := deskHost.localImageInfo(dir, "图 片.png")
	if err != nil {
		t.Fatalf("desktop localImageInfo: %v", err)
	}
	if !strings.HasPrefix(info.URL, "http://127.0.0.1:") || info.MimeType != "image/png" {
		t.Fatalf("unexpected desktop info: %+v", info)
	}
	resp, err := http.Get(info.URL)
	if err != nil {
		t.Fatal(err)
	}
	body, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK || !bytes.Equal(body, testPNGBytes) || resp.Header.Get("Content-Type") != "image/png" {
		t.Fatalf("desktop fetch status=%d ct=%q len=%d", resp.StatusCode, resp.Header.Get("Content-Type"), len(body))
	}

	// Without token -> 401.
	noTok, err := url.Parse(info.URL)
	if err != nil {
		t.Fatal(err)
	}
	q := noTok.Query()
	q.Del("token")
	noTok.RawQuery = q.Encode()
	resp2, err := http.Get(noTok.String())
	if err != nil {
		t.Fatal(err)
	}
	io.Copy(io.Discard, resp2.Body)
	resp2.Body.Close()
	if resp2.StatusCode != http.StatusUnauthorized {
		t.Fatalf("expected 401 without token, got %d", resp2.StatusCode)
	}

	// 2. Web serve mode: /api/local-image behind serve token cookie gate.
	webHost := &Host{opts: Options{Mode: "web"}}
	webInfo, err := webHost.localImageInfo(dir, imgPath)
	if err != nil {
		t.Fatalf("web localImageInfo: %v", err)
	}
	if !strings.HasPrefix(webInfo.URL, "/api/local-image?") {
		t.Fatalf("web URL should be root-relative /api/local-image, got %q", webInfo.URL)
	}

	srv := httptest.NewServer(Handler(NewAPI(webHost), NewHub(), fstest.MapFS{}, "secret-token"))
	defer srv.Close()
	jar, _ := cookiejar.New(nil)
	client := &http.Client{Jar: jar}

	// Unauthenticated request without cookie/token is rejected.
	unauth, err := client.Get(srv.URL + webInfo.URL)
	if err != nil {
		t.Fatal(err)
	}
	io.Copy(io.Discard, unauth.Body)
	unauth.Body.Close()
	if unauth.StatusCode != http.StatusUnauthorized {
		t.Fatalf("expected 401 without serve auth, got %d", unauth.StatusCode)
	}

	// Bootstrap token via query sets cookie and redirects; subsequent <img> GET uses cookie.
	bootURL := srv.URL + webInfo.URL + "&token=secret-token"
	okResp, err := client.Get(bootURL)
	if err != nil {
		t.Fatal(err)
	}
	okBody, _ := io.ReadAll(okResp.Body)
	okResp.Body.Close()
	if okResp.StatusCode != http.StatusOK || !bytes.Equal(okBody, testPNGBytes) {
		t.Fatalf("expected 200 image via cookie auth, got status=%d len=%d body=%s", okResp.StatusCode, len(okBody), string(okBody[:min(200, len(okBody))]))
	}

	// Plain non-image file returns 415 over HTTP.
	txtPath := filepath.Join(dir, "secret.txt")
	if err := os.WriteFile(txtPath, []byte("top secret text"), 0o644); err != nil {
		t.Fatal(err)
	}
	tq := url.Values{}
	tq.Set("cwd", dir)
	tq.Set("path", txtPath)
	badResp, err := client.Get(srv.URL + "/api/local-image?" + tq.Encode())
	if err != nil {
		t.Fatal(err)
	}
	io.Copy(io.Discard, badResp.Body)
	badResp.Body.Close()
	if badResp.StatusCode != http.StatusUnsupportedMediaType {
		t.Fatalf("expected 415 for .txt, got %d", badResp.StatusCode)
	}
}
