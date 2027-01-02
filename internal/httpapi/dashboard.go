package httpapi

import (
	"embed"
	"io"
	"log/slog"
	"net/http"
)

//go:embed dashboard.html dashboard.css dashboard.js
var dashboardFiles embed.FS

func (h *handler) dashboard(w http.ResponseWriter, r *http.Request) {
	if r.URL.Path != "/" {
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("Content-Security-Policy", "default-src 'none'; style-src 'self'; script-src 'self'; connect-src 'self'; base-uri 'none'; form-action 'self'; frame-ancestors 'none'")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("X-Frame-Options", "DENY")
	w.Header().Set("Referrer-Policy", "no-referrer")
	h.writeDashboardFile(w, "dashboard.html")
}

func (h *handler) dashboardAsset(name, contentType string) http.HandlerFunc {
	return func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", contentType)
		w.Header().Set("Cache-Control", "no-cache")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		h.writeDashboardFile(w, name)
	}
}

func (h *handler) writeDashboardFile(w http.ResponseWriter, name string) {
	file, err := dashboardFiles.Open(name)
	if err != nil {
		http.Error(w, "dashboard asset unavailable", http.StatusInternalServerError)
		return
	}
	defer file.Close()
	if _, err := io.Copy(w, file); err != nil {
		logger := h.config.Logger
		if logger == nil {
			logger = slog.Default()
		}
		logger.Error("write dashboard response", "asset", name, "error", err)
	}
}
