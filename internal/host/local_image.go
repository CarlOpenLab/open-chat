package host

import (
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
)

const maxLocalImageBytes = 64 << 20 // 64 MB

var (
	errLocalImageNotFound = errors.New("图片文件不存在或路径无效")
	errLocalImageBadType  = errors.New("仅支持预览图片格式的本地文件")
	errLocalImageTooLarge = errors.New("图片文件过大（超过 64 MB）")
)

var localImageAllowedMimes = map[string]bool{
	"image/png":                true,
	"image/jpeg":               true,
	"image/gif":                true,
	"image/webp":               true,
	"image/avif":               true,
	"image/bmp":                true,
	"image/x-icon":             true,
	"image/vnd.microsoft.icon": true,
	"image/svg+xml":            true,
}

// localImageMimeType returns a safe raster/SVG MIME type for fullPath, falling
// back to magic-byte sniffing so extensionless screenshots still render while
// text/HTML/executable files are never served from this image-only endpoint.
func localImageMimeType(fullPath string) string {
	extType := workspaceMimeType(fullPath)
	if base, _, ok := strings.Cut(extType, ";"); ok {
		extType = base
	}
	extType = strings.ToLower(strings.TrimSpace(extType))
	if localImageAllowedMimes[extType] {
		return extType
	}

	f, err := os.Open(fullPath)
	if err != nil {
		return ""
	}
	defer f.Close()
	var sniff [512]byte
	n, _ := f.Read(sniff[:])
	if n == 0 {
		return ""
	}
	sniffed := strings.ToLower(strings.TrimSpace(strings.SplitN(http.DetectContentType(sniff[:n]), ";", 2)[0]))
	if localImageAllowedMimes[sniffed] && sniffed != "image/svg+xml" {
		return sniffed
	}
	return ""
}

func isWindowsDriveLocalPath(s string) bool {
	return len(s) >= 3 && s[1] == ':' && (s[2] == '\\' || s[2] == '/') &&
		((s[0] >= 'a' && s[0] <= 'z') || (s[0] >= 'A' && s[0] <= 'Z'))
}

func isRemoteOrUnsafeScheme(raw string) bool {
	if isWindowsDriveLocalPath(raw) {
		return false
	}
	i := strings.IndexByte(raw, ':')
	if i <= 1 {
		return false
	}
	for j := 0; j < i; j++ {
		c := raw[j]
		ok := (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z')
		if j > 0 {
			ok = ok || (c >= '0' && c <= '9') || c == '+' || c == '-' || c == '.'
		}
		if !ok {
			return false
		}
	}
	switch strings.ToLower(raw[:i]) {
	case "http", "https", "ftp", "ftps", "ws", "wss", "data", "blob", "javascript", "vbscript", "about", "mailto", "tel":
		return true
	}
	return false
}

func fileURLRawPathFallback(raw string) string {
	rest := raw[len("file:"):]
	lower := strings.ToLower(rest)
	if strings.HasPrefix(lower, "//localhost/") {
		rest = rest[len("//localhost"):]
	} else if strings.HasPrefix(rest, "//") {
		rest = rest[2:]
	}
	if runtime.GOOS == "windows" && len(rest) >= 3 && rest[0] == '/' && rest[2] == ':' {
		rest = rest[1:]
	}
	if un, err := url.PathUnescape(rest); err == nil {
		rest = un
	}
	return rest
}

func localImagePathCandidates(src string) []string {
	raw := strings.TrimSpace(src)
	if len(raw) >= 2 && raw[0] == '<' && raw[len(raw)-1] == '>' {
		raw = strings.TrimSpace(raw[1 : len(raw)-1])
	}
	if raw == "" {
		return nil
	}

	var out []string
	add := func(p string) {
		p = strings.TrimSpace(p)
		if p == "" {
			return
		}
		for _, existing := range out {
			if existing == p {
				return
			}
		}
		out = append(out, p)
	}

	if strings.HasPrefix(strings.ToLower(raw), "file:") {
		if u, err := url.Parse(raw); err == nil {
			p := u.Path
			if u.Host != "" && !strings.EqualFold(u.Host, "localhost") {
				if runtime.GOOS == "windows" && len(u.Host) == 2 && u.Host[1] == ':' {
					p = u.Host + p
				} else {
					p = "//" + u.Host + p
				}
			}
			if runtime.GOOS == "windows" && len(p) >= 3 && p[0] == '/' && p[2] == ':' {
				p = p[1:]
			}
			add(p)
		}
		add(fileURLRawPathFallback(raw))
		return out
	}

	if isRemoteOrUnsafeScheme(raw) {
		return nil
	}
	add(raw)
	if un, err := url.PathUnescape(raw); err == nil && un != raw {
		add(un)
	}
	return out
}

// resolveLocalImagePath resolves an absolute path, file:// URL, ~/ path, or
// cwd-relative path to an existing regular image file. Unlike
// resolveWorkspacePath it intentionally allows paths outside cwd (agents often
// save screenshots to Desktop or /tmp), so it compensates by strictly requiring
// a regular file with a safe image MIME type and a bounded size.
func resolveLocalImagePath(cwd, src string) (string, os.FileInfo, string, error) {
	candidates := localImagePathCandidates(src)
	if len(candidates) == 0 {
		return "", nil, "", fmt.Errorf("%w：%s", errLocalImageNotFound, strings.TrimSpace(src))
	}

	cwdDir := expandHome(strings.TrimSpace(cwd))
	sawBadType := false
	seenAbs := map[string]bool{}

	for _, candidate := range candidates {
		p := expandHome(filepath.FromSlash(candidate))
		if !filepath.IsAbs(p) {
			if cwdDir == "" {
				continue
			}
			p = filepath.Join(cwdDir, p)
		}
		abs, err := filepath.Abs(p)
		if err != nil {
			continue
		}
		abs = filepath.Clean(abs)
		if seenAbs[abs] {
			continue
		}
		seenAbs[abs] = true

		info, err := os.Stat(abs)
		if err != nil || !info.Mode().IsRegular() {
			continue
		}
		ct := localImageMimeType(abs)
		if ct == "" {
			sawBadType = true
			continue
		}
		if info.Size() > maxLocalImageBytes {
			return "", nil, "", errLocalImageTooLarge
		}
		return abs, info, ct, nil
	}

	if sawBadType {
		return "", nil, "", errLocalImageBadType
	}
	return "", nil, "", fmt.Errorf("%w：%s", errLocalImageNotFound, strings.TrimSpace(src))
}

// serveLocalImage streams a local image for inline Markdown/HTML rendering,
// supporting HTTP Range requests. Callers must apply the surrounding auth gate
// (desktop file-server token or serve-mode cookie/bearer token).
func serveLocalImage(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		httpError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	cwd := r.URL.Query().Get("cwd")
	src := r.URL.Query().Get("path")
	fullPath, info, ct, err := resolveLocalImagePath(cwd, src)
	if err != nil {
		status := http.StatusNotFound
		switch {
		case errors.Is(err, errLocalImageBadType):
			status = http.StatusUnsupportedMediaType
		case errors.Is(err, errLocalImageTooLarge):
			status = http.StatusRequestEntityTooLarge
		}
		httpError(w, status, err.Error())
		return
	}

	f, err := os.Open(fullPath)
	if err != nil {
		httpError(w, http.StatusInternalServerError, "无法打开图片文件")
		return
	}
	defer f.Close()

	w.Header().Set("Content-Type", ct)
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Cache-Control", "private, max-age=86400")
	if strings.HasPrefix(ct, "image/svg+xml") {
		w.Header().Set("Content-Security-Policy", "sandbox; default-src 'none'; img-src data: blob:; style-src 'unsafe-inline'")
	}
	http.ServeContent(w, r, filepath.Base(fullPath), info.ModTime(), f)
}

func (h *Host) localImageInfo(cwd, src string) (WorkspaceFileInfo, error) {
	_, info, mt, err := resolveLocalImagePath(cwd, src)
	if err != nil {
		return WorkspaceFileInfo{}, err
	}
	modMs := info.ModTime().UnixMilli()
	q := url.Values{}
	q.Set("cwd", cwd)
	q.Set("path", src)
	q.Set("v", strconv.FormatInt(modMs, 10))

	var fileURL string
	if h.opts.Mode == "web" {
		fileURL = "/api/local-image?" + q.Encode()
	} else {
		baseURL, token, err := h.ensureFileServer()
		if err != nil {
			return WorkspaceFileInfo{}, err
		}
		q.Set("token", token)
		fileURL = baseURL + "/api/local-image?" + q.Encode()
	}

	return WorkspaceFileInfo{
		URL:      fileURL,
		MimeType: mt,
		Size:     info.Size(),
		ModTime:  modMs,
	}, nil
}
