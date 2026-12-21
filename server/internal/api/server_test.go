package api

import (
	"bytes"
	"encoding/json"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/mirza-src/cue/server/internal/config"
	"github.com/mirza-src/cue/server/internal/store"
)

type recordingEnqueuer struct {
	mu  sync.Mutex
	ids []string
}

func (r *recordingEnqueuer) Enqueue(id string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.ids = append(r.ids, id)
}

func (r *recordingEnqueuer) snapshot() []string {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]string(nil), r.ids...)
}

func newTestServer(t *testing.T, token string) (*httptest.Server, *store.Store, *recordingEnqueuer) {
	t.Helper()
	st, err := store.Open(t.TempDir())
	if err != nil {
		t.Fatalf("store.Open: %v", err)
	}
	enq := &recordingEnqueuer{}
	apiSrv := &Server{
		Store:    st,
		Enqueuer: enq,
		Token:    token,
		Version:  "test-1",
		Projects: []config.ProjectConfig{
			{
				ID:          "vitalis",
				Name:        "Vitalis",
				RepoPath:    "/secret/local/path",
				GitHubRepo:  "owner/vitalis",
				Packages:    []string{"dev.vitalis.app"},
				URLPatterns: []string{"vitalis"},
			},
		},
	}
	ts := httptest.NewServer(apiSrv.Handler())
	t.Cleanup(ts.Close)
	return ts, st, enq
}

func buildMultipart(t *testing.T, fields map[string]string, files map[string]struct {
	name string
	data []byte
}) (*bytes.Buffer, string) {
	t.Helper()
	var buf bytes.Buffer
	mw := multipart.NewWriter(&buf)
	for k, v := range fields {
		if err := mw.WriteField(k, v); err != nil {
			t.Fatalf("WriteField %s: %v", k, err)
		}
	}
	for field, f := range files {
		part, err := mw.CreateFormFile(field, f.name)
		if err != nil {
			t.Fatalf("CreateFormFile %s: %v", field, err)
		}
		if _, err := part.Write(f.data); err != nil {
			t.Fatalf("Write %s: %v", field, err)
		}
	}
	if err := mw.Close(); err != nil {
		t.Fatalf("mw.Close: %v", err)
	}
	return &buf, mw.FormDataContentType()
}

func TestAPIIngestAuthAssetsReplyRetryAndProjects(t *testing.T) {
	ts, st, enq := newTestServer(t, "secret-token")

	// /health is unauthenticated.
	resp, err := http.Get(ts.URL + "/health")
	if err != nil {
		t.Fatalf("GET /health: %v", err)
	}
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("expected 200 on /health, got %d", resp.StatusCode)
	}
	if resp.Header.Get("X-Content-Type-Options") != "nosniff" {
		t.Fatalf("missing nosniff header")
	}
	_ = resp.Body.Close()

	// Protected endpoints return 401 without token.
	resp, err = http.Get(ts.URL + "/api/v1/captures")
	if err != nil {
		t.Fatalf("GET /api/v1/captures unauth: %v", err)
	}
	if resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("expected 401 without token, got %d", resp.StatusCode)
	}
	_ = resp.Body.Close()

	// Missing audio returns 400.
	buf, ct := buildMultipart(t, map[string]string{"metadata": "{}"}, nil)
	req, _ := http.NewRequest(http.MethodPost, ts.URL+"/api/v1/ingest", buf)
	req.Header.Set("Authorization", "Bearer secret-token")
	req.Header.Set("Content-Type", ct)
	resp, err = http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("POST ingest missing audio: %v", err)
	}
	if resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("expected 400 for missing audio, got %d", resp.StatusCode)
	}
	_ = resp.Body.Close()

	// Valid multipart ingest with audio, screenshot, and metadata -> 202.
	buf, ct = buildMultipart(t,
		map[string]string{
			"metadata": `{"device":"phone","trigger_mode":"assist","package_name":"dev.vitalis.app","visible_text":["Skip Rest"]}`,
		},
		map[string]struct {
			name string
			data []byte
		}{
			"audio":      {name: "voice.ogg", data: []byte("ogg-bytes")},
			"screenshot": {name: "cap.webp", data: []byte("webp-bytes")},
		},
	)
	req, _ = http.NewRequest(http.MethodPost, ts.URL+"/api/v1/ingest", buf)
	req.Header.Set("Authorization", "Bearer secret-token")
	req.Header.Set("Content-Type", ct)
	resp, err = http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("POST ingest valid: %v", err)
	}
	if resp.StatusCode != http.StatusAccepted {
		body, _ := io.ReadAll(resp.Body)
		t.Fatalf("expected 202, got %d: %s", resp.StatusCode, body)
	}
	var ingestOut struct {
		ID     string `json:"id"`
		Status string `json:"status"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&ingestOut); err != nil {
		t.Fatalf("decode ingest response: %v", err)
	}
	_ = resp.Body.Close()
	if ingestOut.ID == "" || ingestOut.Status != store.StatusQueued {
		t.Fatalf("unexpected ingest response: %+v", ingestOut)
	}

	// Verify asset serving.
	req, _ = http.NewRequest(http.MethodGet, ts.URL+"/api/v1/assets/"+ingestOut.ID+"/screen.webp", nil)
	req.Header.Set("Authorization", "Bearer secret-token")
	resp, err = http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("GET asset: %v", err)
	}
	assetData, _ := io.ReadAll(resp.Body)
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusOK || string(assetData) != "webp-bytes" {
		t.Fatalf("unexpected asset response: status=%d body=%q", resp.StatusCode, string(assetData))
	}

	// Verify path traversal rejection on asset endpoint.
	req, _ = http.NewRequest(http.MethodGet, ts.URL+"/api/v1/assets/"+ingestOut.ID+"/..%2fstate.json", nil)
	req.Header.Set("Authorization", "Bearer secret-token")
	resp, err = http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("GET traversal asset: %v", err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusBadRequest && resp.StatusCode != http.StatusNotFound {
		t.Fatalf("expected 400 or 404 on traversal, got %d", resp.StatusCode)
	}

	// Reply with JSON text.
	req, _ = http.NewRequest(http.MethodPost, ts.URL+"/api/v1/captures/"+ingestOut.ID+"/reply", strings.NewReader(`{"text":"Move it below the timer"}`))
	req.Header.Set("Authorization", "Bearer secret-token")
	req.Header.Set("Content-Type", "application/json")
	resp, err = http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("POST reply json: %v", err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusAccepted {
		t.Fatalf("expected 202 on JSON reply, got %d", resp.StatusCode)
	}

	// Reply with multipart audio.
	buf, ct = buildMultipart(t, nil, map[string]struct {
		name string
		data []byte
	}{
		"audio": {name: "reply.wav", data: []byte("wav-bytes")},
	})
	req, _ = http.NewRequest(http.MethodPost, ts.URL+"/api/v1/captures/"+ingestOut.ID+"/reply", buf)
	req.Header.Set("Authorization", "Bearer secret-token")
	req.Header.Set("Content-Type", ct)
	resp, err = http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("POST reply multipart: %v", err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusAccepted {
		t.Fatalf("expected 202 on multipart reply, got %d", resp.StatusCode)
	}

	gotCap, ok := st.Get(ingestOut.ID)
	if !ok {
		t.Fatalf("capture missing from store")
	}
	if len(gotCap.FollowUps) != 1 || gotCap.FollowUps[0].Text != "Move it below the timer" {
		t.Fatalf("unexpected follow-ups: %+v", gotCap.FollowUps)
	}
	if len(gotCap.PendingAudioFiles) != 1 || !strings.HasSuffix(gotCap.PendingAudioFiles[0], ".wav") {
		t.Fatalf("unexpected pending audio files: %+v", gotCap.PendingAudioFiles)
	}

	// Retry endpoint.
	_, _ = st.Update(ingestOut.ID, func(c *store.Capture) {
		c.Status = store.StatusFailed
		c.Error = "boom"
	})
	req, _ = http.NewRequest(http.MethodPost, ts.URL+"/api/v1/captures/"+ingestOut.ID+"/retry", nil)
	req.Header.Set("Authorization", "Bearer secret-token")
	resp, err = http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("POST retry: %v", err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusAccepted {
		t.Fatalf("expected 202 on retry, got %d", resp.StatusCode)
	}
	retried, _ := st.Get(ingestOut.ID)
	if retried.Status != store.StatusQueued || retried.Error != "" {
		t.Fatalf("expected queued with cleared error after retry, got %+v", retried)
	}

	// Projects endpoint must omit local repo_path.
	req, _ = http.NewRequest(http.MethodGet, ts.URL+"/api/v1/projects", nil)
	req.Header.Set("Authorization", "Bearer secret-token")
	resp, err = http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("GET projects: %v", err)
	}
	projBody, _ := io.ReadAll(resp.Body)
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("expected 200 on projects, got %d", resp.StatusCode)
	}
	if strings.Contains(string(projBody), "/secret/local/path") || strings.Contains(string(projBody), "repo_path") {
		t.Fatalf("projects endpoint leaked local path: %s", projBody)
	}

	// Ingest + JSON reply + multipart reply + retry = 4 enqueues.
	if got := len(enq.snapshot()); got != 4 {
		t.Fatalf("expected 4 enqueues, got %d (%v)", got, enq.snapshot())
	}
}
