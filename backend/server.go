package main

import (
	"cmp"
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime"
	"net/http"
	"os"
	"path"
	"slices"
	"strings"
	"time"
)

type Server struct {
	cfg     Config
	yt      *YtDlp
	meta    *Metadata
	set     *SettingsStore
	m       *Manager
	infoSem chan struct{}
	prevSem chan struct{}
	done    <-chan struct{} // closed on shutdown to end event streams
}

func NewServer(cfg Config, yt *YtDlp, meta *Metadata, set *SettingsStore, m *Manager, done <-chan struct{}) http.Handler {
	s := &Server{cfg: cfg, yt: yt, meta: meta, set: set, m: m, infoSem: make(chan struct{}, 3), prevSem: make(chan struct{}, 3), done: done}
	api := http.NewServeMux()
	api.HandleFunc("POST /api/info", s.info)
	api.HandleFunc("POST /api/search", s.search)
	api.HandleFunc("GET /api/preview", s.preview)
	api.HandleFunc("GET /api/downloads", func(w http.ResponseWriter, r *http.Request) { writeJSON(w, 200, m.List()) })
	api.HandleFunc("POST /api/downloads", s.add)
	api.HandleFunc("POST /api/downloads/{id}/cancel", s.action(m.Cancel))
	api.HandleFunc("POST /api/downloads/{id}/retry", s.action(m.Retry))
	api.HandleFunc("DELETE /api/downloads/{id}", func(w http.ResponseWriter, r *http.Request) {
		s.action(func(id string) error { return m.Delete(id, r.URL.Query().Get("file") == "true") })(w, r)
	})
	api.HandleFunc("GET /api/downloads/{id}/file", s.file)
	api.HandleFunc("PUT /api/downloads/{id}/tags", s.setTags)
	api.HandleFunc("GET /api/metadata", s.searchMetadata)
	api.HandleFunc("GET /api/settings", func(w http.ResponseWriter, r *http.Request) { writeJSON(w, 200, set.Get()) })
	api.HandleFunc("PUT /api/settings", s.setSettings)
	api.HandleFunc("GET /api/events", s.events)
	if cfg.StaticDir != "" {
		api.Handle("GET /", http.FileServer(http.Dir(cfg.StaticDir)))
	}

	root := http.NewServeMux()
	root.HandleFunc("GET /api/health", func(w http.ResponseWriter, r *http.Request) { writeJSON(w, 200, map[string]string{"status": "ok"}) })
	// Rejects state-changing requests that other websites trigger in the browser.
	root.Handle("/", http.NewCrossOriginProtection().Handler(s.auth(api)))
	return root
}

func (s *Server) auth(next http.Handler) http.Handler {
	if s.cfg.AuthUser == "" {
		return next
	}
	eq := func(a, b string) int {
		x, y := sha256.Sum256([]byte(a)), sha256.Sum256([]byte(b))
		return subtle.ConstantTimeCompare(x[:], y[:])
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		u, p, _ := r.BasicAuth()
		if eq(u, s.cfg.AuthUser)&eq(p, s.cfg.AuthPassword) != 1 {
			w.Header().Set("WWW-Authenticate", `Basic realm="yt-downloader", charset="UTF-8"`)
			writeError(w, http.StatusUnauthorized, errors.New("Anmeldung erforderlich"))
			return
		}
		next.ServeHTTP(w, r)
	})
}

func (s *Server) info(w http.ResponseWriter, r *http.Request) {
	var req struct {
		URL string `json:"url"`
	}
	if !readJSON(w, r, &req) {
		return
	}
	if err := s.yt.validateURL(req.URL); err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	s.lookup(w, r, func(ctx context.Context) (Info, error) { return s.yt.Info(ctx, req.URL) })
}

func (s *Server) search(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Query string `json:"query"`
	}
	if !readJSON(w, r, &req) {
		return
	}
	query := strings.Join(strings.Fields(req.Query), " ")
	if query == "" || len(query) > maxQueryLength {
		writeError(w, http.StatusBadRequest, fmt.Errorf("der Suchbegriff muss 1 bis %d Zeichen lang sein", maxQueryLength))
		return
	}
	s.lookup(w, r, func(ctx context.Context) (Info, error) { return s.yt.Search(ctx, query) })
}

// preview streams the audio of a video that is not downloaded yet.
func (s *Server) preview(w http.ResponseWriter, r *http.Request) {
	u := r.URL.Query().Get("url")
	if err := s.yt.validateURL(u); err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	select {
	case s.prevSem <- struct{}{}:
		defer func() { <-s.prevSem }()
	default:
		writeError(w, http.StatusServiceUnavailable, errors.New("es laufen schon zu viele Vorschauen"))
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 30*time.Minute)
	defer cancel()
	err := s.yt.Preview(ctx, u, func(contentType string) io.Writer {
		w.Header().Set("Content-Type", contentType)
		w.Header().Set("Cache-Control", "no-store")
		return w
	})
	if err != nil {
		writeError(w, http.StatusBadGateway, err)
	}
}

// lookup runs a yt-dlp query with a time limit, a few at a time.
func (s *Server) lookup(w http.ResponseWriter, r *http.Request, f func(context.Context) (Info, error)) {
	ctx, cancel := context.WithTimeout(r.Context(), 90*time.Second)
	defer cancel()
	select {
	case s.infoSem <- struct{}{}:
		defer func() { <-s.infoSem }()
	case <-ctx.Done():
		writeError(w, http.StatusServiceUnavailable, errors.New("Server ist ausgelastet"))
		return
	}
	info, err := f(ctx)
	if err != nil {
		writeError(w, http.StatusBadGateway, err)
		return
	}
	writeJSON(w, http.StatusOK, info)
}

func (s *Server) add(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Format  string `json:"format"`
		Quality string `json:"quality"`
		// AutoTags looks up music metadata online; it applies to audio only.
		AutoTags bool `json:"autoTags"`
		Items    []struct {
			URL       string `json:"url"`
			Title     string `json:"title"`
			Thumbnail string `json:"thumbnail"`
		} `json:"items"`
	}
	if !readJSON(w, r, &req) {
		return
	}
	defaults := s.set.Get()
	req.Format = cmp.Or(req.Format, defaults.Formats[0])
	req.Quality = cmp.Or(req.Quality, defaults.Quality)
	if req.Format != "mp4" {
		req.Quality = "best"
	}
	if !slices.Contains(formats, req.Format) || !slices.Contains(qualities, req.Quality) {
		writeError(w, http.StatusBadRequest, errors.New("ungültiges Format oder ungültige Qualität"))
		return
	}
	if len(req.Items) == 0 || len(req.Items) > maxPlaylistItems {
		writeError(w, http.StatusBadRequest, fmt.Errorf("es sind 1 bis %d Einträge erlaubt", maxPlaylistItems))
		return
	}
	jobs := make([]Job, 0, len(req.Items))
	for _, it := range req.Items {
		if err := s.yt.validateURL(it.URL); err != nil {
			writeError(w, http.StatusBadRequest, err)
			return
		}
		if it.Title == "" {
			it.Title = it.URL
		}
		jobs = append(jobs, Job{URL: it.URL, Title: it.Title, Thumbnail: it.Thumbnail, Format: req.Format, Quality: req.Quality, AutoTags: req.AutoTags && req.Format != "mp4"})
	}
	added := s.m.Add(jobs)
	writeJSON(w, http.StatusCreated, map[string]int{"added": added, "skipped": len(jobs) - added})
}

func (s *Server) setSettings(w http.ResponseWriter, r *http.Request) {
	var v Settings
	if !readJSON(w, r, &v) {
		return
	}
	if err := v.validate(); err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	if err := s.set.Set(v); err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	writeJSON(w, http.StatusOK, v)
}

func (s *Server) searchMetadata(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	list, err := s.meta.Search(r.Context(), q.Get("title"), q.Get("artist"), 0)
	if err != nil {
		writeError(w, http.StatusBadGateway, err)
		return
	}
	writeJSON(w, http.StatusOK, list[:min(len(list), 15)])
}

func (s *Server) setTags(w http.ResponseWriter, r *http.Request) {
	var t Tags
	if !readJSON(w, r, &t) {
		return
	}
	if err := t.validate(); err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	s.action(func(id string) error { return s.m.SetTags(r.Context(), id, t) })(w, r)
}

func (s *Server) action(f func(id string) error) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		switch err := f(r.PathValue("id")); {
		case err == nil:
			w.WriteHeader(http.StatusNoContent)
		case errors.Is(err, errNotFound), errors.Is(err, errFileGone):
			writeError(w, http.StatusNotFound, err)
		case errors.Is(err, errState):
			writeError(w, http.StatusConflict, err)
		default:
			writeError(w, http.StatusInternalServerError, err)
		}
	}
}

func (s *Server) file(w http.ResponseWriter, r *http.Request) {
	j, err := s.m.Get(r.PathValue("id"))
	if err != nil || j.Status != Completed {
		writeError(w, http.StatusNotFound, errNotFound)
		return
	}
	f, err := os.OpenInRoot(s.cfg.DownloadDir, j.Filename)
	if err != nil {
		writeError(w, http.StatusNotFound, errFileGone)
		return
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	w.Header().Set("Content-Disposition", mime.FormatMediaType("attachment", map[string]string{"filename": path.Base(j.Filename)}))
	http.ServeContent(w, r, path.Base(j.Filename), st.ModTime(), f)
}

// events streams the complete list on every change, at most twice per second.
func (s *Server) events(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("X-Accel-Buffering", "no") // nginx reverse proxies
	rc := http.NewResponseController(w)
	ch, unsubscribe := s.m.Subscribe()
	defer unsubscribe()
	keepAlive := time.NewTicker(20 * time.Second)
	defer keepAlive.Stop()

	for {
		data, err := json.Marshal(s.m.List())
		if err != nil {
			return
		}
		if _, err := fmt.Fprintf(w, "data: %s\n\n", data); err != nil || rc.Flush() != nil {
			return
		}
		select {
		case <-time.After(500 * time.Millisecond):
		case <-r.Context().Done():
			return
		case <-s.done:
			return
		}
		for waiting := true; waiting; {
			select {
			case <-ch:
				waiting = false
			case <-keepAlive.C:
				if _, err := fmt.Fprint(w, ": ping\n\n"); err != nil || rc.Flush() != nil {
					return
				}
			case <-r.Context().Done():
				return
			case <-s.done:
				return
			}
		}
	}
}

func readJSON(w http.ResponseWriter, r *http.Request, v any) bool {
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20)).Decode(v); err != nil {
		writeError(w, http.StatusBadRequest, errors.New("ungültige Anfrage"))
		return false
	}
	return true
}

func writeJSON(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	json.NewEncoder(w).Encode(v)
}

func writeError(w http.ResponseWriter, code int, err error) {
	writeJSON(w, code, map[string]string{"error": err.Error()})
}
