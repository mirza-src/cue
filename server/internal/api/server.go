package api

import (
	"crypto/subtle"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime"
	"net/http"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/mirza-src/cue/server/internal/config"
	"github.com/mirza-src/cue/server/internal/store"
)

const maxUploadBytes = 25 << 20 // 25 MB

// Enqueuer schedules capture IDs for async pipeline processing.
type Enqueuer interface {
	Enqueue(id string)
}

// Server serves the cue HTTP v1 API.
type Server struct {
	Store    *store.Store
	Enqueuer Enqueuer
	Projects []config.ProjectConfig
	Token    string
	Version  string
}

// Handler returns the configured http.Handler with security headers and bearer auth.
func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /health", s.handleHealth)
	mux.HandleFunc("POST /api/v1/ingest", s.handleIngest)
	mux.HandleFunc("GET /api/v1/captures", s.handleListCaptures)
	mux.HandleFunc("GET /api/v1/captures/{id}", s.handleGetCapture)
	mux.HandleFunc("POST /api/v1/captures/{id}/reply", s.handleReply)
	mux.HandleFunc("POST /api/v1/captures/{id}/retry", s.handleRetry)
	mux.HandleFunc("GET /api/v1/assets/{id}/{filename}", s.handleAsset)
	mux.HandleFunc("GET /api/v1/projects", s.handleProjects)

	return s.middleware(mux)
}

func (s *Server) middleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-Content-Type-Options", "nosniff")

		if r.URL.Path != "/health" && s.Token != "" {
			if !checkBearer(r.Header.Get("Authorization"), s.Token) {
				writeError(w, http.StatusUnauthorized, "unauthorized")
				return
			}
		}
		next.ServeHTTP(w, r)
	})
}

func checkBearer(header, expected string) bool {
	if !strings.HasPrefix(header, "Bearer ") {
		return false
	}
	got := strings.TrimPrefix(header, "Bearer ")
	if len(got) != len(expected) {
		return false
	}
	return subtle.ConstantTimeCompare([]byte(got), []byte(expected)) == 1
}

func (s *Server) handleHealth(w http.ResponseWriter, _ *http.Request) {
	version := s.Version
	if version == "" {
		version = "dev"
	}
	writeJSON(w, http.StatusOK, map[string]string{
		"status":  "ok",
		"version": version,
	})
}

func (s *Server) handleIngest(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, maxUploadBytes)
	if err := r.ParseMultipartForm(10 << 20); err != nil {
		var maxErr *http.MaxBytesError
		if errors.As(err, &maxErr) {
			writeError(w, http.StatusRequestEntityTooLarge, "upload exceeds 25 MB limit")
			return
		}
		writeError(w, http.StatusBadRequest, "invalid multipart form: "+err.Error())
		return
	}
	if r.MultipartForm != nil {
		defer func() { _ = r.MultipartForm.RemoveAll() }()
	}

	audioFile, audioHeader, err := r.FormFile("audio")
	if err != nil {
		writeError(w, http.StatusBadRequest, "missing required audio file")
		return
	}
	defer func() { _ = audioFile.Close() }()

	audioExt := normalizeAudioExt(audioHeader.Filename)
	audioName := "audio" + audioExt

	var meta store.Metadata
	rawMeta := strings.TrimSpace(r.FormValue("metadata"))
	if rawMeta != "" {
		if err := json.Unmarshal([]byte(rawMeta), &meta); err != nil {
			writeError(w, http.StatusBadRequest, "invalid metadata JSON: "+err.Error())
			return
		}
	}

	c, err := s.Store.Create(meta)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "failed to create capture")
		return
	}

	if _, err := s.Store.SaveAsset(c.ID, audioName, audioFile); err != nil {
		writeError(w, http.StatusInternalServerError, "failed to save audio asset")
		return
	}

	if rawMeta != "" {
		_ = s.Store.WriteLog(c.ID, "assist.json", []byte(rawMeta))
	}

	hasScreenshot := false
	screenshotName := ""
	if ssFile, ssHeader, ssErr := r.FormFile("screenshot"); ssErr == nil {
		defer func() { _ = ssFile.Close() }()
		screenshotName = "screen" + normalizeImageExt(ssHeader.Filename)
		if _, err := s.Store.SaveAsset(c.ID, screenshotName, ssFile); err != nil {
			writeError(w, http.StatusInternalServerError, "failed to save screenshot asset")
			return
		}
		hasScreenshot = true
	} else if !errors.Is(ssErr, http.ErrMissingFile) {
		writeError(w, http.StatusBadRequest, "invalid screenshot field")
		return
	}

	c, err = s.Store.Update(c.ID, func(capState *store.Capture) {
		capState.HasAudio = true
		capState.AudioFilename = audioName
		capState.HasScreenshot = hasScreenshot
		capState.ScreenshotFilename = screenshotName
	})
	if err != nil {
		writeError(w, http.StatusInternalServerError, "failed to update capture")
		return
	}

	if s.Enqueuer != nil {
		s.Enqueuer.Enqueue(c.ID)
	}

	writeJSON(w, http.StatusAccepted, map[string]string{
		"id":         c.ID,
		"status":     c.Status,
		"created_at": c.CreatedAt,
	})
}

func (s *Server) handleListCaptures(w http.ResponseWriter, r *http.Request) {
	limit := store.DefaultListLimit
	if raw := strings.TrimSpace(r.URL.Query().Get("limit")); raw != "" {
		n, err := strconv.Atoi(raw)
		if err != nil || n <= 0 {
			writeError(w, http.StatusBadRequest, "invalid limit query parameter")
			return
		}
		limit = n
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"captures": s.Store.List(limit),
	})
}

func (s *Server) handleGetCapture(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	c, ok := s.Store.Get(id)
	if !ok {
		writeError(w, http.StatusNotFound, "capture not found")
		return
	}
	writeJSON(w, http.StatusOK, c)
}

func (s *Server) handleReply(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	existing, ok := s.Store.Get(id)
	if !ok {
		writeError(w, http.StatusNotFound, "capture not found")
		return
	}

	ct := r.Header.Get("Content-Type")
	mediaType, _, _ := mime.ParseMediaType(ct)

	var updated *store.Capture
	var err error

	if mediaType == "multipart/form-data" {
		r.Body = http.MaxBytesReader(w, r.Body, maxUploadBytes)
		if err := r.ParseMultipartForm(10 << 20); err != nil {
			var maxErr *http.MaxBytesError
			if errors.As(err, &maxErr) {
				writeError(w, http.StatusRequestEntityTooLarge, "upload exceeds 25 MB limit")
				return
			}
			writeError(w, http.StatusBadRequest, "invalid multipart form: "+err.Error())
			return
		}
		if r.MultipartForm != nil {
			defer func() { _ = r.MultipartForm.RemoveAll() }()
		}
		audioFile, audioHeader, fErr := r.FormFile("audio")
		if fErr != nil {
			writeError(w, http.StatusBadRequest, "missing required audio file")
			return
		}
		defer func() { _ = audioFile.Close() }()

		seq := len(existing.FollowUps) + len(existing.PendingAudioFiles) + 1
		filename := fmt.Sprintf("followup-%d%s", seq, normalizeAudioExt(audioHeader.Filename))
		if _, err := s.Store.SaveAsset(id, filename, audioFile); err != nil {
			writeError(w, http.StatusInternalServerError, "failed to save follow-up audio")
			return
		}
		updated, err = s.Store.Update(id, func(c *store.Capture) {
			c.PendingAudioFiles = append(c.PendingAudioFiles, filename)
			c.Status = store.StatusQueued
			c.ClarificationQuestion = ""
			c.Error = ""
		})
	} else {
		var body struct {
			Text string `json:"text"`
		}
		if decErr := json.NewDecoder(io.LimitReader(r.Body, 1<<20)).Decode(&body); decErr != nil {
			writeError(w, http.StatusBadRequest, "invalid JSON body")
			return
		}
		text := strings.TrimSpace(body.Text)
		if text == "" {
			writeError(w, http.StatusBadRequest, "text is required")
			return
		}
		now := time.Now().UTC().Format(time.RFC3339)
		updated, err = s.Store.Update(id, func(c *store.Capture) {
			c.FollowUps = append(c.FollowUps, store.FollowUp{
				Text:      text,
				CreatedAt: now,
			})
			c.Status = store.StatusQueued
			c.ClarificationQuestion = ""
			c.Error = ""
		})
	}

	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			writeError(w, http.StatusNotFound, "capture not found")
			return
		}
		writeError(w, http.StatusInternalServerError, "failed to update capture")
		return
	}

	if s.Enqueuer != nil {
		s.Enqueuer.Enqueue(id)
	}

	writeJSON(w, http.StatusAccepted, map[string]string{
		"id":         updated.ID,
		"status":     updated.Status,
		"updated_at": updated.UpdatedAt,
	})
}

func (s *Server) handleRetry(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	updated, err := s.Store.Update(id, func(c *store.Capture) {
		c.Status = store.StatusQueued
		c.Error = ""
	})
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			writeError(w, http.StatusNotFound, "capture not found")
			return
		}
		if errors.Is(err, store.ErrInvalidPath) {
			writeError(w, http.StatusBadRequest, "invalid capture id")
			return
		}
		writeError(w, http.StatusInternalServerError, "failed to retry capture")
		return
	}

	if s.Enqueuer != nil {
		s.Enqueuer.Enqueue(id)
	}

	writeJSON(w, http.StatusAccepted, map[string]string{
		"id":         updated.ID,
		"status":     updated.Status,
		"updated_at": updated.UpdatedAt,
	})
}

func (s *Server) handleAsset(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	filename := r.PathValue("filename")

	assetPath, err := s.Store.AssetPath(id, filename)
	if err != nil {
		if errors.Is(err, store.ErrInvalidPath) {
			writeError(w, http.StatusBadRequest, "invalid asset path")
			return
		}
		if errors.Is(err, store.ErrNotFound) {
			writeError(w, http.StatusNotFound, "asset not found")
			return
		}
		writeError(w, http.StatusInternalServerError, "failed to locate asset")
		return
	}

	if ct := contentTypeForExt(filepath.Ext(assetPath)); ct != "" {
		w.Header().Set("Content-Type", ct)
	}
	http.ServeFile(w, r, assetPath)
}

func (s *Server) handleProjects(w http.ResponseWriter, _ *http.Request) {
	type publicProject struct {
		ID          string   `json:"id"`
		Name        string   `json:"name"`
		GitHubRepo  string   `json:"github_repo"`
		Packages    []string `json:"packages"`
		URLPatterns []string `json:"url_patterns"`
	}
	out := make([]publicProject, len(s.Projects))
	for i, p := range s.Projects {
		pkgs := p.Packages
		if pkgs == nil {
			pkgs = []string{}
		}
		urls := p.URLPatterns
		if urls == nil {
			urls = []string{}
		}
		out[i] = publicProject{
			ID:          p.ID,
			Name:        p.Name,
			GitHubRepo:  p.GitHubRepo,
			Packages:    pkgs,
			URLPatterns: urls,
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"projects": out,
	})
}

func normalizeAudioExt(filename string) string {
	switch strings.ToLower(filepath.Ext(filename)) {
	case ".ogg", ".m4a", ".wav", ".webm":
		return strings.ToLower(filepath.Ext(filename))
	default:
		return ".ogg"
	}
}

func normalizeImageExt(filename string) string {
	switch strings.ToLower(filepath.Ext(filename)) {
	case ".webp", ".png":
		return strings.ToLower(filepath.Ext(filename))
	case ".jpg", ".jpeg":
		return ".jpg"
	default:
		return ".webp"
	}
}

func contentTypeForExt(ext string) string {
	switch strings.ToLower(ext) {
	case ".webp":
		return "image/webp"
	case ".png":
		return "image/png"
	case ".jpg", ".jpeg":
		return "image/jpeg"
	case ".ogg":
		return "audio/ogg"
	case ".m4a":
		return "audio/mp4"
	case ".wav":
		return "audio/wav"
	case ".webm":
		return "audio/webm"
	case ".json":
		return "application/json"
	case ".log", ".txt":
		return "text/plain; charset=utf-8"
	default:
		return "application/octet-stream"
	}
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func writeError(w http.ResponseWriter, status int, msg string) {
	writeJSON(w, status, map[string]string{"error": msg})
}
