package viewer

import (
	"bufio"
	"bytes"
	"context"
	"crypto/sha256"
	"embed"
	"encoding/base64"
	"errors"
	"fmt"
	"html/template"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/dense-analysis/crumb/internal/review"
)

//go:embed web
var webAssets embed.FS

var pageTemplate = template.Must(template.New("index.html").Funcs(template.FuncMap{
	"foldMarker": foldMarker,
	"plural":     review.Plural,
	"rows":       webRows,
	"preview":    previewCode,
	"sections":   inlineSections,
}).ParseFS(webAssets, "web/index.html", "web/LICENSE"))

// pageData supplies review content and presentation settings to the HTML template.
type pageData struct {
	review.Review              // Decoded patch and review metadata.
	FileIDs       []webFileID  // Storage keys and diff fingerprints in file order.
	Added         int          // Total inserted source rows.
	Removed       int          // Total deleted source rows.
	Briefs        int          // Number of previews, counting each group once.
	Policy        string       // Content security policy for a standalone export.
	CSS           template.CSS // Embedded stylesheet for a standalone export.
	Script        template.JS  // Embedded JavaScript for a standalone export.
}

// webFileID separates a file's saved state from the patch version it describes.
type webFileID struct {
	Key  string // Hash of the path and its occurrence among repeated paths.
	Diff string // Hash of the file diff independent of generated previews.
}

// treeEntry represents a sidebar folder or a link to one file in the review.
type treeEntry struct {
	Name     string       // Path component shown in the tree.
	Path     string       // Full path for the tooltip.
	Key      string       // Stable file anchor key, empty for folders.
	Current  bool         // Whether this is the first file in the diff.
	Children []*treeEntry // Direct children in order of first appearance.
}

// FileTree groups links by directory without reordering the patch or merging repeated files.
func (page pageData) FileTree() []*treeEntry {
	root := &treeEntry{}
	folders := make(map[string]*treeEntry)
	for i, file := range page.Files {
		parent := root
		path := file.Path()
		for slash, char := range path {
			if char != '/' {
				continue
			}
			prefix := path[:slash+1]
			folder := folders[prefix]
			if folder == nil {
				name := path[len(parent.Path):slash]
				if name == "" {
					name = "/"
				}
				folder = &treeEntry{Name: name, Path: prefix}
				folders[prefix] = folder
				parent.Children = append(parent.Children, folder)
			}
			parent = folder
		}
		parent.Children = append(parent.Children, &treeEntry{
			Name:    file.Name(),
			Path:    path,
			Key:     page.FileIDs[i].Key,
			Current: i == 0,
		})
	}
	return root.Children
}

// Fingerprint the patch, independent of generated previews and block boundaries.
func diffFingerprint(file review.File) string {
	h := sha256.New()
	write := func(text string) { _, _ = h.Write([]byte(text)) }
	write(strconv.Quote(file.OldPath) + " " + strconv.Quote(file.NewPath) + "\n")
	for _, header := range file.Header {
		write(header + "\n")
	}
	for _, hunk := range file.Hunks {
		write(hunk.Header + "\n")
		hunk.WriteRows(write)
	}
	return base64.RawURLEncoding.EncodeToString(h.Sum(nil))
}

// makePage builds the template data with file fingerprints and review-wide counts.
func makePage(result review.Review) pageData {
	page := pageData{Review: result}
	occurrences := make(map[string]int)
	for _, file := range result.Files {
		// A patch can contain the same path more than once.
		path := file.Path()
		key := sha256.Sum256([]byte(strconv.Itoa(occurrences[path]) + ":" + path))
		occurrences[path]++
		page.FileIDs = append(page.FileIDs, webFileID{
			Key:  base64.RawURLEncoding.EncodeToString(key[:]),
			Diff: diffFingerprint(file),
		})
		page.Added += file.Added
		page.Removed += file.Removed
		for _, section := range inlineSections(file) {
			if section.IsBrief {
				page.Briefs++
			}
		}
	}

	return page
}

// WriteHTML exports a self-contained review suitable for CI artifacts.
func WriteHTML(w io.Writer, result review.Review) error {
	css, err := webAssets.ReadFile("web/style.css")
	if err != nil {
		return err
	}
	js, err := webAssets.ReadFile("web/review.js")
	if err != nil {
		return err
	}
	hash := func(asset []byte) string {
		sum := sha256.Sum256(asset)
		return "'sha256-" + base64.StdEncoding.EncodeToString(sum[:]) + "'"
	}
	page := makePage(result)
	page.Policy = "default-src 'none'; base-uri 'none'; style-src " + hash(css) + "; script-src " + hash(js)
	// These literals are shipped with the executable. The template escapes
	// all text originating in the patch and manifest.
	page.CSS, page.Script = template.CSS(css), template.JS(js)
	return renderPage(w, page)
}

// renderPage writes the rendered review page and reports template or output errors.
func renderPage(w io.Writer, page pageData) error {
	buffer := bufio.NewWriterSize(w, 32<<10)
	if err := pageTemplate.Execute(buffer, page); err != nil {
		return err
	}
	return buffer.Flush()
}

// Read decodes a review file or a single review from stdin for "-".
func Read(filename string, stdin io.Reader) (review.Review, review.Patch, error) {
	title := filepath.Base(filename)
	var input review.Artifact
	var err error
	if filename == "-" {
		title = "Piped diff"
		input, err = io.ReadAll(stdin)
	} else {
		input, err = os.ReadFile(filename)
	}
	if err != nil {
		return review.Review{}, nil, err
	}
	return review.ReadArtifact(input, title)
}

// webReview caches the loaded review and its rendered representations.
type webReview struct {
	mu       sync.Mutex    // Serializes file checks, reloads and lazy rendering.
	filename string        // Path to check on each request, or "-" for piped input.
	info     os.FileInfo   // File identity, size and timestamp at the last successful load.
	result   review.Review // Parsed review used to render the current responses.
	raw      review.Patch  // Unannotated patch bytes for the raw diff endpoint.
	html     []byte        // Rendered page, nil until requested after a load.
	json     []byte        // Encoded review, nil until requested after a load.
}

// refresh reloads a changed file and discards its previously rendered responses on success.
func (v *webReview) refresh() error {
	if v.filename == "-" {
		return nil
	}
	info, err := os.Stat(v.filename)
	if err != nil {
		return err
	}
	// crumb -o can replace the file without changing its size or timestamp.
	if v.info != nil && os.SameFile(v.info, info) && v.info.Size() == info.Size() && v.info.ModTime().Equal(info.ModTime()) {
		return nil
	}
	result, raw, err := Read(v.filename, nil)
	if err != nil {
		return err
	}
	v.info, v.result, v.raw = info, result, raw
	v.html, v.json = nil, nil
	return nil
}

// Cache each representation on first use. Returned bytes stay valid after a reload.
func (v *webReview) body(path string) ([]byte, error) {
	v.mu.Lock()
	defer v.mu.Unlock()
	if err := v.refresh(); err != nil {
		return nil, err
	}
	switch path {
	case "/raw.diff":
		return v.raw, nil
	case "/review.json":
		if v.json == nil {
			var buf bytes.Buffer
			if err := review.WriteJSON(&buf, v.result); err != nil {
				return nil, err
			}
			v.json = buf.Bytes()
		}
		return v.json, nil
	default:
		if v.html == nil {
			var buf bytes.Buffer
			if err := renderPage(&buf, makePage(v.result)); err != nil {
				return nil, err
			}
			v.html = buf.Bytes()
		}
		return v.html, nil
	}
}

// reviewHandler serves the review, its data exports and embedded assets with browser safety
// headers.
func reviewHandler(v *webReview) http.Handler {
	mux := http.NewServeMux()
	for pattern, contentType := range map[string]string{
		"GET /{$}":         "text/html; charset=utf-8",
		"GET /raw.diff":    "text/plain; charset=utf-8",
		"GET /review.json": "application/json; charset=utf-8",
	} {
		mux.HandleFunc(pattern, func(w http.ResponseWriter, r *http.Request) {
			body, err := v.body(r.URL.Path)
			if err != nil {
				http.Error(w, "Could not load the review. Check the file and refresh the page.", http.StatusInternalServerError)
				return
			}
			w.Header().Set("Content-Type", contentType)
			w.Write(body)
		})
	}
	for name, contentType := range map[string]string{
		"style.css": "text/css; charset=utf-8",
		"review.js": "text/javascript; charset=utf-8",
	} {
		body, err := webAssets.ReadFile("web/" + name)
		if err != nil {
			panic(err)
		}
		mux.HandleFunc("GET /"+name, func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", contentType)
			w.Write(body)
		})
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("Content-Security-Policy", "default-src 'none'; style-src 'self'; script-src 'self'; frame-ancestors 'none'; base-uri 'none'")
		mux.ServeHTTP(w, r)
	})
}

// listenWeb binds a loopback listener and remembers its port when a cache is available.
func listenWeb(port int, cacheDir string) (net.Listener, error) {
	listen := func(port int) (net.Listener, error) {
		return net.Listen("tcp4", fmt.Sprintf("127.0.0.1:%d", port))
	}
	if cacheDir == "" {
		return listen(port)
	}

	portFile := filepath.Join(cacheDir, "crumb", "viewer-port")
	if port == 0 {
		data, _ := os.ReadFile(portFile)
		if last, err := strconv.ParseUint(strings.TrimSpace(string(data)), 10, 16); err == nil && last != 0 {
			if listener, err := listen(int(last)); err == nil {
				return listener, nil
			}
		}
	}

	listener, err := listen(port)
	if err != nil {
		return nil, err
	}
	// An unavailable cache shouldn't prevent the viewer from starting.
	if err := os.MkdirAll(filepath.Dir(portFile), 0o700); err == nil {
		bound := listener.Addr().(*net.TCPAddr).Port
		_ = os.WriteFile(portFile, []byte(strconv.Itoa(bound)), 0o600)
	}
	return listener, nil
}

// Serve prints the loopback URL and serves a review until cancellation or server failure.
func Serve(ctx context.Context, port int, filename string, stdin io.Reader) error {
	v := &webReview{filename: filename}
	if filename == "-" {
		var err error
		v.result, v.raw, err = Read(filename, stdin)
		if err != nil {
			return err
		}
	} else if err := v.refresh(); err != nil {
		return err
	}

	cacheDir, _ := os.UserCacheDir()
	listener, err := listenWeb(port, cacheDir)
	if err != nil {
		return err
	}
	defer listener.Close()

	host := listener.Addr().String()
	handler := reviewHandler(v)
	server := &http.Server{
		ReadHeaderTimeout: 5 * time.Second,
		Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.Host != host {
				http.Error(w, "Open CRUMB using its printed URL.", http.StatusForbidden)
				return
			}
			handler.ServeHTTP(w, r)
		}),
	}
	stop := context.AfterFunc(ctx, func() { server.Close() })
	defer stop()

	fmt.Printf("CRUMB review at http://%s/\n", host)
	if err := server.Serve(listener); !errors.Is(err, http.ErrServerClosed) {
		return err
	}
	return nil
}
