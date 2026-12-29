package web

import (
	"bytes"
	"log"
	"mime"
	"net/http"
	"slices"
	"strings"
	"time"
)

// media serves the file of a message, which the owner's browser may cache.
func (web *Web) media(w http.ResponseWriter, r *http.Request) {
	m, err := web.wa.Media(r.Context(), r.FormValue("chat"), r.FormValue("m"))
	if err != nil {
		log.Printf("abrir mídia: %v", err)
		http.Error(w, err.Error(), http.StatusNotFound)
		return
	}
	ct, disposition := safeType(m.MIME)
	h := w.Header()
	h.Set("Content-Type", ct)
	h.Set("Content-Disposition", mime.FormatMediaType(disposition, map[string]string{"filename": m.Name}))
	h.Set("Cache-Control", "private, max-age=86400")
	http.ServeContent(w, r, "", time.Time{}, bytes.NewReader(m.Data)) // handles the ranges players ask for
}

// safeType lets the browser display only harmless formats. The type is chosen
// by whoever sent the file: an HTML or SVG shown here would run as this site.
func safeType(sent string) (contentType, disposition string) {
	mt, _, err := mime.ParseMediaType(sent)
	if err == nil && (slices.Contains([]string{"image/jpeg", "image/png", "image/webp", "image/gif", "application/pdf"}, mt) ||
		strings.HasPrefix(mt, "audio/") || strings.HasPrefix(mt, "video/")) {
		return mt, "inline"
	}
	return "application/octet-stream", "attachment"
}
