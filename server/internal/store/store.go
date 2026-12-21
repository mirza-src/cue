package store

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"
)

const (
	StatusQueued             = "queued"
	StatusTranscribing       = "transcribing"
	StatusTriaging           = "triaging"
	StatusNeedsClarification = "needs_clarification"
	StatusTicketCreated      = "ticket_created"
	StatusWorking            = "working"
	StatusPROpened           = "pr_opened"
	StatusDone               = "done"
	StatusFailed             = "failed"

	DefaultListLimit = 30
	MaxListLimit     = 200
)

var (
	// ErrNotFound indicates a requested capture or asset does not exist.
	ErrNotFound = errors.New("not found")
	// ErrInvalidPath indicates an unsafe capture ID or asset filename.
	ErrInvalidPath = errors.New("invalid path")
)

// Metadata contains client-supplied context about the captured screen and device.
type Metadata struct {
	Device       string   `json:"device"`
	TriggerMode  string   `json:"trigger_mode"`
	PackageName  string   `json:"package_name"`
	ActivityName string   `json:"activity_name"`
	URL          string   `json:"url"`
	WindowTitle  string   `json:"window_title"`
	VisibleText  []string `json:"visible_text"`
	ProjectHint  string   `json:"project_hint"`
	CapturedAt   string   `json:"captured_at"`
}

// FollowUp stores a user reply appended after initial capture.
type FollowUp struct {
	Text      string `json:"text"`
	CreatedAt string `json:"created_at"`
}

// Ticket holds structured triage output.
type Ticket struct {
	ProjectID             string  `json:"project_id"`
	Confidence            float64 `json:"confidence"`
	Title                 string  `json:"title"`
	Summary               string  `json:"summary"`
	Problem               string  `json:"problem"`
	ExpectedBehavior      string  `json:"expected_behavior"`
	ScreenContext         string  `json:"screen_context"`
	Scope                 string  `json:"scope"`
	NeedsClarification    bool    `json:"needs_clarification"`
	ClarificationQuestion string  `json:"clarification_question"`
}

// Capture represents the full persisted state of a single capture.
type Capture struct {
	ID                    string     `json:"id"`
	Status                string     `json:"status"`
	CreatedAt             string     `json:"created_at"`
	UpdatedAt             string     `json:"updated_at"`
	Metadata              Metadata   `json:"metadata"`
	Transcript            string     `json:"transcript"`
	FollowUps             []FollowUp `json:"follow_ups"`
	Ticket                *Ticket    `json:"ticket"`
	IssueURL              string     `json:"issue_url"`
	IssueNumber           int        `json:"issue_number,omitempty"`
	PRURL                 string     `json:"pr_url"`
	Branch                string     `json:"branch"`
	ClarificationQuestion string     `json:"clarification_question"`
	Error                 string     `json:"error"`
	HasScreenshot         bool       `json:"has_screenshot"`
	HasAudio              bool       `json:"has_audio"`
	AudioFilename         string     `json:"audio_filename,omitempty"`
	ScreenshotFilename    string     `json:"screenshot_filename,omitempty"`
	PendingAudioFiles     []string   `json:"pending_audio_files,omitempty"`
}

// CaptureSummary is the compact list projection returned by GET /api/v1/captures.
type CaptureSummary struct {
	ID                    string `json:"id"`
	Status                string `json:"status"`
	CreatedAt             string `json:"created_at"`
	UpdatedAt             string `json:"updated_at"`
	ProjectID             string `json:"project_id"`
	Title                 string `json:"title"`
	Transcript            string `json:"transcript"`
	IssueURL              string `json:"issue_url"`
	PRURL                 string `json:"pr_url"`
	ClarificationQuestion string `json:"clarification_question"`
	Error                 string `json:"error"`
}

// Store is a thread-safe file-backed capture store.
type Store struct {
	mu          sync.RWMutex
	dataDir     string
	capturesDir string
	captures    map[string]*Capture
}

// Open initializes the store directory and loads existing captures from disk.
func Open(dataDir string) (*Store, error) {
	absData, err := filepath.Abs(dataDir)
	if err != nil {
		return nil, fmt.Errorf("resolve data dir: %w", err)
	}
	capturesDir := filepath.Join(absData, "captures")
	if err := os.MkdirAll(capturesDir, 0o755); err != nil {
		return nil, fmt.Errorf("create captures dir: %w", err)
	}
	s := &Store{
		dataDir:     absData,
		capturesDir: capturesDir,
		captures:    make(map[string]*Capture),
	}
	if err := s.loadAll(); err != nil {
		return nil, err
	}
	return s, nil
}

func (s *Store) loadAll() error {
	entries, err := os.ReadDir(s.capturesDir)
	if err != nil {
		return fmt.Errorf("read captures dir: %w", err)
	}
	for _, entry := range entries {
		if !entry.IsDir() {
			continue
		}
		id := entry.Name()
		if !isSafeSegment(id) {
			continue
		}
		statePath := filepath.Join(s.capturesDir, id, "state.json")
		data, err := os.ReadFile(statePath)
		if err != nil {
			if errors.Is(err, os.ErrNotExist) {
				continue
			}
			return fmt.Errorf("read state %q: %w", statePath, err)
		}
		var c Capture
		if err := json.Unmarshal(data, &c); err != nil {
			return fmt.Errorf("parse state %q: %w", statePath, err)
		}
		if c.ID == "" {
			c.ID = id
		}
		if c.FollowUps == nil {
			c.FollowUps = []FollowUp{}
		}
		s.captures[c.ID] = &c
	}
	return nil
}

// DataDir returns the store's absolute root data directory.
func (s *Store) DataDir() string {
	return s.dataDir
}

// Create creates a new queued capture with a sortable unique ID.
func (s *Store) Create(meta Metadata) (*Capture, error) {
	now := time.Now().UTC()
	id, err := generateID(now)
	if err != nil {
		return nil, err
	}
	ts := now.Format(time.RFC3339)
	if meta.VisibleText == nil {
		meta.VisibleText = []string{}
	}
	c := &Capture{
		ID:        id,
		Status:    StatusQueued,
		CreatedAt: ts,
		UpdatedAt: ts,
		Metadata:  cloneMetadata(meta),
		FollowUps: []FollowUp{},
	}

	s.mu.Lock()
	defer s.mu.Unlock()

	dir, err := s.captureDirLocked(id)
	if err != nil {
		return nil, err
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return nil, fmt.Errorf("create capture dir: %w", err)
	}
	if err := writeStateAtomic(dir, c); err != nil {
		return nil, err
	}
	s.captures[id] = c
	return cloneCapture(c), nil
}

// Get returns a copy of the capture with the given ID.
func (s *Store) Get(id string) (*Capture, bool) {
	if !isSafeSegment(id) {
		return nil, false
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	c, ok := s.captures[id]
	if !ok {
		return nil, false
	}
	return cloneCapture(c), true
}

// List returns capture summaries sorted newest-first.
func (s *Store) List(limit int) []CaptureSummary {
	if limit <= 0 {
		limit = DefaultListLimit
	}
	if limit > MaxListLimit {
		limit = MaxListLimit
	}

	s.mu.RLock()
	all := make([]*Capture, 0, len(s.captures))
	for _, c := range s.captures {
		all = append(all, c)
	}
	sort.Slice(all, func(i, j int) bool {
		if all[i].CreatedAt != all[j].CreatedAt {
			return all[i].CreatedAt > all[j].CreatedAt
		}
		return all[i].ID > all[j].ID
	})
	if len(all) > limit {
		all = all[:limit]
	}
	out := make([]CaptureSummary, len(all))
	for i, c := range all {
		summary := CaptureSummary{
			ID:                    c.ID,
			Status:                c.Status,
			CreatedAt:             c.CreatedAt,
			UpdatedAt:             c.UpdatedAt,
			Transcript:            c.Transcript,
			IssueURL:              c.IssueURL,
			PRURL:                 c.PRURL,
			ClarificationQuestion: c.ClarificationQuestion,
			Error:                 c.Error,
		}
		if c.Ticket != nil {
			summary.ProjectID = c.Ticket.ProjectID
			summary.Title = c.Ticket.Title
		}
		out[i] = summary
	}
	s.mu.RUnlock()
	return out
}

// ListByStatus returns IDs of captures currently in the given status, oldest-first.
func (s *Store) ListByStatus(status string) []string {
	s.mu.RLock()
	defer s.mu.RUnlock()
	var matches []*Capture
	for _, c := range s.captures {
		if c.Status == status {
			matches = append(matches, c)
		}
	}
	sort.Slice(matches, func(i, j int) bool {
		if matches[i].CreatedAt != matches[j].CreatedAt {
			return matches[i].CreatedAt < matches[j].CreatedAt
		}
		return matches[i].ID < matches[j].ID
	})
	ids := make([]string, len(matches))
	for i, c := range matches {
		ids[i] = c.ID
	}
	return ids
}

// Update mutates a capture under lock, updates UpdatedAt, and persists atomically.
func (s *Store) Update(id string, fn func(*Capture)) (*Capture, error) {
	if !isSafeSegment(id) {
		return nil, ErrInvalidPath
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	c, ok := s.captures[id]
	if !ok {
		return nil, ErrNotFound
	}
	next := cloneCapture(c)
	fn(next)
	next.ID = id
	next.UpdatedAt = time.Now().UTC().Format(time.RFC3339)
	if next.FollowUps == nil {
		next.FollowUps = []FollowUp{}
	}
	dir, err := s.captureDirLocked(id)
	if err != nil {
		return nil, err
	}
	if err := writeStateAtomic(dir, next); err != nil {
		return nil, err
	}
	s.captures[id] = next
	return cloneCapture(next), nil
}

// CaptureDir validates id and returns the absolute path to its directory.
func (s *Store) CaptureDir(id string) (string, error) {
	return s.captureDirLocked(id)
}

func (s *Store) captureDirLocked(id string) (string, error) {
	if !isSafeSegment(id) {
		return "", ErrInvalidPath
	}
	base := filepath.Clean(s.capturesDir)
	dir := filepath.Clean(filepath.Join(base, id))
	if !isWithin(base, dir) {
		return "", ErrInvalidPath
	}
	return dir, nil
}

// SaveAsset writes an uploaded asset safely inside the capture directory.
func (s *Store) SaveAsset(id, filename string, r io.Reader) (string, error) {
	target, dir, err := s.resolveAssetTarget(id, filename)
	if err != nil {
		return "", err
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", fmt.Errorf("create capture dir: %w", err)
	}
	tmp, err := os.CreateTemp(dir, ".asset-*")
	if err != nil {
		return "", fmt.Errorf("create temp asset: %w", err)
	}
	tmpPath := tmp.Name()
	cleanup := true
	defer func() {
		if cleanup {
			_ = os.Remove(tmpPath)
		}
	}()
	if _, err := io.Copy(tmp, r); err != nil {
		_ = tmp.Close()
		return "", fmt.Errorf("write asset %q: %w", filename, err)
	}
	if err := tmp.Close(); err != nil {
		return "", fmt.Errorf("close asset %q: %w", filename, err)
	}
	if err := os.Rename(tmpPath, target); err != nil {
		return "", fmt.Errorf("commit asset %q: %w", filename, err)
	}
	cleanup = false
	return target, nil
}

// AssetPath validates id and filename and returns the asset path if it exists.
func (s *Store) AssetPath(id, filename string) (string, error) {
	target, _, err := s.resolveAssetTarget(id, filename)
	if err != nil {
		return "", err
	}
	info, err := os.Stat(target)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return "", ErrNotFound
		}
		return "", err
	}
	if info.IsDir() {
		return "", ErrInvalidPath
	}
	return target, nil
}

// WriteLog writes content atomically to filename inside the capture directory.
func (s *Store) WriteLog(id, filename string, content []byte) error {
	target, dir, err := s.resolveAssetTarget(id, filename)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return fmt.Errorf("create capture dir: %w", err)
	}
	return writeFileAtomic(dir, target, content)
}

func (s *Store) resolveAssetTarget(id, filename string) (string, string, error) {
	if !isSafeSegment(id) || !isSafeSegment(filename) {
		return "", "", ErrInvalidPath
	}
	dir, err := s.captureDirLocked(id)
	if err != nil {
		return "", "", err
	}
	target := filepath.Clean(filepath.Join(dir, filename))
	if !isWithin(dir, target) {
		return "", "", ErrInvalidPath
	}
	return target, dir, nil
}

func isSafeSegment(name string) bool {
	if name == "" || name == "." || name == ".." {
		return false
	}
	if strings.ContainsAny(name, "/\\\x00") {
		return false
	}
	if strings.Contains(name, "..") {
		return false
	}
	if filepath.Base(name) != name {
		return false
	}
	return true
}

func isWithin(base, target string) bool {
	rel, err := filepath.Rel(base, target)
	if err != nil {
		return false
	}
	if rel == "." || rel == ".." {
		return false
	}
	return !strings.HasPrefix(rel, ".."+string(filepath.Separator))
}

func generateID(now time.Time) (string, error) {
	var b [4]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", fmt.Errorf("generate capture id: %w", err)
	}
	return now.Format("20060102-150405") + "-" + hex.EncodeToString(b[:]), nil
}

func writeStateAtomic(dir string, c *Capture) error {
	data, err := json.MarshalIndent(c, "", "  ")
	if err != nil {
		return fmt.Errorf("marshal state: %w", err)
	}
	data = append(data, '\n')
	return writeFileAtomic(dir, filepath.Join(dir, "state.json"), data)
}

func writeFileAtomic(dir, target string, data []byte) error {
	tmp, err := os.CreateTemp(dir, ".tmp-*")
	if err != nil {
		return fmt.Errorf("create temp file: %w", err)
	}
	tmpPath := tmp.Name()
	cleanup := true
	defer func() {
		if cleanup {
			_ = os.Remove(tmpPath)
		}
	}()
	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		return fmt.Errorf("write temp file: %w", err)
	}
	if err := tmp.Close(); err != nil {
		return fmt.Errorf("close temp file: %w", err)
	}
	if err := os.Rename(tmpPath, target); err != nil {
		return fmt.Errorf("rename temp file: %w", err)
	}
	cleanup = false
	return nil
}

func cloneMetadata(m Metadata) Metadata {
	out := m
	if m.VisibleText != nil {
		out.VisibleText = append([]string(nil), m.VisibleText...)
	} else {
		out.VisibleText = []string{}
	}
	return out
}

func cloneCapture(c *Capture) *Capture {
	out := *c
	out.Metadata = cloneMetadata(c.Metadata)
	if c.FollowUps != nil {
		out.FollowUps = append([]FollowUp(nil), c.FollowUps...)
	} else {
		out.FollowUps = []FollowUp{}
	}
	if c.Ticket != nil {
		t := *c.Ticket
		out.Ticket = &t
	}
	if c.PendingAudioFiles != nil {
		out.PendingAudioFiles = append([]string(nil), c.PendingAudioFiles...)
	}
	return &out
}
