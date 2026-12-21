package triage

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/mirza-src/cue/server/internal/config"
	"github.com/mirza-src/cue/server/internal/store"
)

func TestMatchProjectDeterministicPriority(t *testing.T) {
	projects := []config.ProjectConfig{
		{
			ID:             "alpha",
			Name:           "Alpha",
			Packages:       []string{"com.example.alpha"},
			URLPatterns:    []string{"https://alpha.local", "alpha"},
			WindowPatterns: []string{"Alpha Studio"},
		},
		{
			ID:             "beta",
			Name:           "Beta",
			Packages:       []string{"com.example.beta"},
			URLPatterns:    []string{"beta.local"},
			WindowPatterns: []string{"Beta Dashboard"},
		},
	}

	// Priority 1: explicit project_hint wins over package, url, window.
	p, reason := MatchProjectDeterministic(store.Metadata{
		ProjectHint: "beta",
		PackageName: "com.example.alpha",
		URL:         "https://alpha.local/home",
		WindowTitle: "Alpha Studio",
	}, projects)
	if p == nil || p.ID != "beta" || reason != "project_hint" {
		t.Fatalf("expected beta via project_hint, got %+v (%q)", p, reason)
	}

	// Priority 2: exact package_name wins over url and window.
	p, reason = MatchProjectDeterministic(store.Metadata{
		PackageName: "com.example.beta",
		URL:         "https://alpha.local/home",
		WindowTitle: "Alpha Studio",
	}, projects)
	if p == nil || p.ID != "beta" || reason != "package_name" {
		t.Fatalf("expected beta via package_name, got %+v (%q)", p, reason)
	}

	// Priority 3: url pattern wins over window pattern.
	p, reason = MatchProjectDeterministic(store.Metadata{
		URL:         "https://beta.local/settings",
		WindowTitle: "Alpha Studio",
	}, projects)
	if p == nil || p.ID != "beta" || reason != "url_pattern" {
		t.Fatalf("expected beta via url_pattern, got %+v (%q)", p, reason)
	}

	// Priority 4: case-insensitive window_title substring match.
	p, reason = MatchProjectDeterministic(store.Metadata{
		WindowTitle: "Mozilla Firefox — beta dashboard",
	}, projects)
	if p == nil || p.ID != "beta" || reason != "window_pattern" {
		t.Fatalf("expected beta via window_pattern, got %+v (%q)", p, reason)
	}

	// No match.
	p, reason = MatchProjectDeterministic(store.Metadata{
		PackageName: "com.unknown.app",
		WindowTitle: "Notes",
	}, projects)
	if p != nil || reason != "" {
		t.Fatalf("expected no match, got %+v (%q)", p, reason)
	}
}

func TestLLMTriagerMultimodalAndFencedJSON(t *testing.T) {
	imgBytes := []byte("RIFFfakewebp")
	imgPath := filepath.Join(t.TempDir(), "screen.webp")
	if err := os.WriteFile(imgPath, imgBytes, 0o644); err != nil {
		t.Fatalf("write screenshot: %v", err)
	}

	var capturedBody map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/chat/completions" {
			t.Errorf("unexpected path: %s", r.URL.Path)
			http.Error(w, "not found", http.StatusNotFound)
			return
		}
		if err := json.NewDecoder(r.Body).Decode(&capturedBody); err != nil {
			t.Errorf("decode request: %v", err)
			http.Error(w, "bad json", http.StatusBadRequest)
			return
		}
		// Return fenced JSON without project_id so deterministic match fills it in.
		respContent := "```json\n" + `{
  "project_id": "",
  "confidence": 0.88,
  "title": "Move skip button below timer",
  "summary": "Reposition button",
  "problem": "Hard to reach",
  "expected_behavior": "Button below timer",
  "screen_context": "Timer view",
  "scope": "ui",
  "needs_clarification": false,
  "clarification_question": ""
}` + "\n```"
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"choices": []map[string]any{
				{"message": map[string]any{"content": respContent}},
			},
		})
	}))
	defer srv.Close()

	tri := NewLLM(config.LLMConfig{
		BaseURL:        srv.URL + "/v1",
		Model:          "text-model",
		VisionModel:    "vision-model",
		TimeoutSeconds: 10,
	})

	ticket, err := tri.Triage(context.Background(), Input{
		Metadata: store.Metadata{
			PackageName: "com.example.timer",
			VisibleText: []string{"Skip", "Skip", "  ", "Timer"},
		},
		Transcript:     "Move the skip button down",
		FollowUps:      []store.FollowUp{{Text: "Below the countdown", CreatedAt: "2026-12-21T17:00:00Z"}},
		ScreenshotPath: imgPath,
		Projects: []config.ProjectConfig{
			{ID: "timer-app", Name: "Timer App", Packages: []string{"com.example.timer"}},
		},
	})
	if err != nil {
		t.Fatalf("Triage: %v", err)
	}

	if capturedBody["model"] != "vision-model" {
		t.Fatalf("expected vision-model, got %v", capturedBody["model"])
	}

	msgs, _ := capturedBody["messages"].([]any)
	if len(msgs) != 2 {
		t.Fatalf("expected 2 messages, got %d", len(msgs))
	}
	userMsg := msgs[1].(map[string]any)
	parts, ok := userMsg["content"].([]any)
	if !ok || len(parts) != 2 {
		t.Fatalf("expected multimodal content parts, got %#v", userMsg["content"])
	}
	textPart := parts[0].(map[string]any)["text"].(string)
	if strings.Count(textPart, "- Skip\n") != 1 {
		t.Fatalf("expected deduplicated VisibleText, got:\n%s", textPart)
	}
	if !strings.Contains(textPart, "Below the countdown") {
		t.Fatalf("expected follow-up in prompt, got:\n%s", textPart)
	}
	imgPart := parts[1].(map[string]any)["image_url"].(map[string]any)["url"].(string)
	wantPrefix := "data:image/webp;base64," + base64.StdEncoding.EncodeToString(imgBytes)
	if imgPart != wantPrefix {
		t.Fatalf("unexpected image data URL: %q", imgPart)
	}

	if ticket.ProjectID != "timer-app" {
		t.Fatalf("expected deterministic project fallback 'timer-app', got %q", ticket.ProjectID)
	}
	if ticket.Title != "Move skip button below timer" {
		t.Fatalf("unexpected title: %q", ticket.Title)
	}
	if ticket.Confidence != 0.88 {
		t.Fatalf("unexpected confidence: %v", ticket.Confidence)
	}
}
