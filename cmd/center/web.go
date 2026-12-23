package main

import (
	"net/http"
	"os"
	"path/filepath"
	"strings"

	"github.com/3130585774/netflow/pkg/store"
)

func (a *app) serveWeb(w http.ResponseWriter, r *http.Request) {
	if strings.HasPrefix(r.URL.Path, "/api/") || strings.HasPrefix(r.URL.Path, "/v1/") {
		writeErr(w, "not found", http.StatusNotFound)
		return
	}
	switch {
	case r.URL.Path == "/" || r.URL.Path == "/login":
		serveSPAIndex(w, r, publicWebDir)
	case strings.HasPrefix(r.URL.Path, "/public/"):
		if !serveStaticFile(w, r, publicWebDir, strings.TrimPrefix(r.URL.Path, "/public/")) {
			http.NotFound(w, r)
		}
	case r.URL.Path == "/app" || strings.HasPrefix(r.URL.Path, "/app/"):
		if _, ok := a.userFromRequest(r); !ok {
			serveUnauthenticatedWeb(w, r)
			return
		}
		serveStaticOrIndex(w, r, customerWebDir, strings.TrimPrefix(strings.TrimPrefix(r.URL.Path, "/app"), "/"))
	case r.URL.Path == "/admin" || strings.HasPrefix(r.URL.Path, "/admin/"):
		u, ok := a.userFromRequest(r)
		if !ok || u.Role != store.RoleAdmin {
			serveUnauthenticatedWeb(w, r)
			return
		}
		serveStaticOrIndex(w, r, adminWebDir, strings.TrimPrefix(strings.TrimPrefix(r.URL.Path, "/admin"), "/"))
	default:
		serveSPAIndex(w, r, publicWebDir)
	}
}

func serveUnauthenticatedWeb(w http.ResponseWriter, r *http.Request) {
	if isDirectStaticPath(r.URL.Path) {
		http.NotFound(w, r)
		return
	}
	serveSPAIndex(w, r, publicWebDir)
}

func serveStaticOrIndex(w http.ResponseWriter, r *http.Request, root, cleanPath string) {
	if cleanPath == "" {
		serveSPAIndex(w, r, root)
		return
	}
	if serveStaticFile(w, r, root, cleanPath) {
		return
	}
	if isDirectStaticPath(cleanPath) {
		http.NotFound(w, r)
		return
	}
	serveSPAIndex(w, r, root)
}

func serveStaticFile(w http.ResponseWriter, r *http.Request, root, rel string) bool {
	cleanPath := strings.TrimPrefix(filepath.Clean("/"+rel), string(os.PathSeparator))
	path := filepath.Join(root, cleanPath)
	if !strings.HasPrefix(path, filepath.Clean(root)+string(os.PathSeparator)) && filepath.Clean(path) != filepath.Clean(root) {
		http.NotFound(w, r)
		return true
	}
	if info, err := os.Stat(path); err == nil && !info.IsDir() {
		http.ServeFile(w, r, path)
		return true
	}
	return false
}

func serveSPAIndex(w http.ResponseWriter, r *http.Request, root string) {
	index := filepath.Join(root, "index.html")
	if _, err := os.Stat(index); err != nil {
		matches, _ := filepath.Glob(filepath.Join(root, "*.html"))
		if len(matches) == 0 {
			http.Error(w, "web frontend not built; run `npm --prefix web install && npm --prefix web run build`", http.StatusNotFound)
			return
		}
		index = matches[0]
	}
	http.ServeFile(w, r, index)
}

func isDirectStaticPath(path string) bool {
	return strings.Contains(path, "/assets/") || filepath.Ext(path) != ""
}
