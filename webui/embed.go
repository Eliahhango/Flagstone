package webui

import (
	"embed"
	"io/fs"
	"mime"
	"net/http"
	"path"
	"strings"
)

//go:embed all:dist
var distFS embed.FS

// Handler serves the embedded static Next.js export from webui/dist.
// Directory routes resolve to their index.html (matching trailingSlash: true),
// and unknown non-asset paths fall back to the root SPA shell. No files are
// served outside the embedded tree.
func Handler() http.Handler {
	sub, err := fs.Sub(distFS, "dist")
	if err != nil {
		return http.NotFoundHandler()
	}
	fileServer := http.FileServer(http.FS(sub))
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		clean := path.Clean("/" + r.URL.Path)
		rel := strings.TrimPrefix(clean, "/")
		if rel == "" {
			rel = "index.html"
		}

		info, statErr := fs.Stat(sub, rel)
		if statErr != nil {
			// Unknown non-asset path falls back to the SPA shell.
			if strings.Contains(path.Base(rel), ".") {
				http.NotFound(w, r)
				return
			}
			r = r.Clone(r.Context())
			r.URL.Path = "/"
			rel = "index.html"
			info, statErr = fs.Stat(sub, rel)
		}
		if statErr != nil {
			http.NotFound(w, r)
			return
		}

		if info.IsDir() {
			indexRel := path.Join(rel, "index.html")
			if _, err := fs.Stat(sub, indexRel); err != nil {
				http.NotFound(w, r)
				return
			}
			if !strings.HasSuffix(r.URL.Path, "/") {
				target := r.URL.Path + "/"
				if r.URL.RawQuery != "" {
					target += "?" + r.URL.RawQuery
				}
				http.Redirect(w, r, target, http.StatusMovedPermanently)
				return
			}
			r = r.Clone(r.Context())
			r.URL.Path = "/" + rel + "/"
			rel = indexRel
		}

		if ext := path.Ext(rel); ext != "" {
			if typ := mime.TypeByExtension(ext); typ != "" {
				w.Header().Set("Content-Type", typ)
			}
		}
		if strings.HasPrefix(rel, "_next/static/") {
			w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
		}
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("Referrer-Policy", "strict-origin-when-cross-origin")
		w.Header().Set("Content-Security-Policy", "default-src 'self'; script-src 'self' 'unsafe-inline'; style-src 'self' 'unsafe-inline'; img-src 'self' data:; font-src 'self'; connect-src 'self'; base-uri 'self'; form-action 'self'")
		fileServer.ServeHTTP(w, r)
	})
}
