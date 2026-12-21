package triage

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/mirza-src/cue/server/internal/config"
	"github.com/mirza-src/cue/server/internal/store"
)

// Input contains all context passed to a Triager.
type Input struct {
	Metadata       store.Metadata
	Transcript     string
	FollowUps      []store.FollowUp
	ScreenshotPath string
	Projects       []config.ProjectConfig
}

// Triager converts a raw capture into a structured Ticket.
type Triager interface {
	Triage(ctx context.Context, in Input) (store.Ticket, error)
}

// MatchProjectDeterministic matches a capture to a configured project using
// deterministic metadata priority: project_hint, package_name, url_patterns, window_patterns.
func MatchProjectDeterministic(meta store.Metadata, projects []config.ProjectConfig) (*config.ProjectConfig, string) {
	if hint := strings.TrimSpace(meta.ProjectHint); hint != "" {
		for i := range projects {
			if projects[i].ID == hint {
				return &projects[i], "project_hint"
			}
		}
		for i := range projects {
			if strings.EqualFold(projects[i].ID, hint) {
				return &projects[i], "project_hint"
			}
		}
	}

	if pkg := strings.TrimSpace(meta.PackageName); pkg != "" {
		for i := range projects {
			for _, candidate := range projects[i].Packages {
				if strings.TrimSpace(candidate) == pkg {
					return &projects[i], "package_name"
				}
			}
		}
	}

	if rawURL := strings.TrimSpace(meta.URL); rawURL != "" {
		lowerURL := strings.ToLower(rawURL)
		for i := range projects {
			for _, pattern := range projects[i].URLPatterns {
				p := strings.ToLower(strings.TrimSpace(pattern))
				if p == "" {
					continue
				}
				if strings.HasPrefix(lowerURL, p) || strings.Contains(lowerURL, p) {
					return &projects[i], "url_pattern"
				}
			}
		}
	}

	if title := strings.TrimSpace(meta.WindowTitle); title != "" {
		lowerTitle := strings.ToLower(title)
		for i := range projects {
			for _, pattern := range projects[i].WindowPatterns {
				p := strings.ToLower(strings.TrimSpace(pattern))
				if p == "" {
					continue
				}
				if strings.Contains(lowerTitle, p) {
					return &projects[i], "window_pattern"
				}
			}
		}
	}

	return nil, ""
}

// LLMTriager calls an OpenAI-compatible /chat/completions endpoint to triage captures.
type LLMTriager struct {
	Config config.LLMConfig
	Client *http.Client
}

// NewLLM constructs an LLMTriager with defaults applied.
func NewLLM(cfg config.LLMConfig) *LLMTriager {
	timeout := time.Duration(cfg.TimeoutSeconds) * time.Second
	if timeout <= 0 {
		timeout = time.Duration(config.DefaultLLMTimeout) * time.Second
	}
	return &LLMTriager{
		Config: cfg,
		Client: &http.Client{Timeout: timeout},
	}
}

type chatMessage struct {
	Role    string `json:"role"`
	Content any    `json:"content"`
}

type contentPart struct {
	Type     string    `json:"type"`
	Text     string    `json:"text,omitempty"`
	ImageURL *imageURL `json:"image_url,omitempty"`
}

type imageURL struct {
	URL string `json:"url"`
}

type chatRequest struct {
	Model       string        `json:"model"`
	Messages    []chatMessage `json:"messages"`
	Temperature float64       `json:"temperature"`
}

type chatResponse struct {
	Choices []struct {
		Message struct {
			Content string `json:"content"`
		} `json:"message"`
	} `json:"choices"`
}

// Triage sends a multimodal or text triage request and parses a strict JSON Ticket.
func (t *LLMTriager) Triage(ctx context.Context, in Input) (store.Ticket, error) {
	baseURL := strings.TrimRight(strings.TrimSpace(t.Config.BaseURL), "/")
	if baseURL == "" {
		return store.Ticket{}, fmt.Errorf("llm base_url is required")
	}

	match, matchReason := MatchProjectDeterministic(in.Metadata, in.Projects)
	hasImage := false
	var imgDataURL string
	if strings.TrimSpace(in.ScreenshotPath) != "" {
		dataURL, err := encodeImageDataURL(in.ScreenshotPath)
		if err != nil {
			return store.Ticket{}, fmt.Errorf("read screenshot: %w", err)
		}
		imgDataURL = dataURL
		hasImage = true
	}

	model := strings.TrimSpace(t.Config.Model)
	if hasImage && strings.TrimSpace(t.Config.VisionModel) != "" {
		model = strings.TrimSpace(t.Config.VisionModel)
	}
	if model == "" {
		model = config.DefaultLLMModel
	}

	userText := buildUserPrompt(in, match, matchReason)
	var userContent any = userText
	if hasImage {
		userContent = []contentPart{
			{Type: "text", Text: userText},
			{Type: "image_url", ImageURL: &imageURL{URL: imgDataURL}},
		}
	}

	reqBody := chatRequest{
		Model: model,
		Messages: []chatMessage{
			{Role: "system", Content: systemPrompt},
			{Role: "user", Content: userContent},
		},
		Temperature: 0,
	}
	payload, err := json.Marshal(reqBody)
	if err != nil {
		return store.Ticket{}, fmt.Errorf("encode triage request: %w", err)
	}

	timeout := time.Duration(t.Config.TimeoutSeconds) * time.Second
	if timeout > 0 {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, timeout)
		defer cancel()
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, baseURL+"/chat/completions", bytes.NewReader(payload))
	if err != nil {
		return store.Ticket{}, fmt.Errorf("build triage request: %w", err)
	}
	req.Header.Set("Content-Type", "application/json")
	if envName := strings.TrimSpace(t.Config.APIKeyEnv); envName != "" {
		if key := strings.TrimSpace(os.Getenv(envName)); key != "" {
			req.Header.Set("Authorization", "Bearer "+key)
		}
	}

	client := t.Client
	if client == nil {
		client = &http.Client{Timeout: timeout}
	}
	resp, err := client.Do(req)
	if err != nil {
		return store.Ticket{}, fmt.Errorf("llm triage request: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()

	body, err := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	if err != nil {
		return store.Ticket{}, fmt.Errorf("read triage response: %w", err)
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return store.Ticket{}, fmt.Errorf("llm triage HTTP %d: %.500s", resp.StatusCode, strings.TrimSpace(string(body)))
	}

	var parsed chatResponse
	if err := json.Unmarshal(body, &parsed); err != nil {
		return store.Ticket{}, fmt.Errorf("decode triage response: %w", err)
	}
	if len(parsed.Choices) == 0 {
		return store.Ticket{}, fmt.Errorf("llm triage returned no choices")
	}

	raw := stripCodeFence(parsed.Choices[0].Message.Content)
	var ticket store.Ticket
	if err := json.Unmarshal([]byte(raw), &ticket); err != nil {
		return store.Ticket{}, fmt.Errorf("parse ticket JSON: %w (raw: %.300s)", err, raw)
	}

	if match != nil && strings.TrimSpace(ticket.ProjectID) == "" {
		ticket.ProjectID = match.ID
	}
	if ticket.Confidence < 0 {
		ticket.Confidence = 0
	} else if ticket.Confidence > 1 {
		ticket.Confidence = 1
	}
	return ticket, nil
}

const systemPrompt = `You triage voice + screenshot feedback captures into a single strict JSON object.
Respond with JSON only (no markdown fences, no prose). Required fields:
{
  "project_id": "matching project id from the catalog or empty string if unknown",
  "confidence": 0.0,
  "title": "concise imperative title",
  "summary": "1-2 sentence summary of the requested change or bug",
  "problem": "what is wrong or inconvenient",
  "expected_behavior": "desired behavior after the fix",
  "screen_context": "what screen or UI state the screenshot/metadata shows",
  "scope": "ui | bug | logic | small | medium | large",
  "needs_clarification": false,
  "clarification_question": ""
}
Set needs_clarification to true only if essential information is missing or ambiguous (e.g. unclear target project or contradictory request).`

func buildUserPrompt(in Input, match *config.ProjectConfig, matchReason string) string {
	var b strings.Builder
	b.WriteString("## Configured Projects\n")
	if len(in.Projects) == 0 {
		b.WriteString("(none configured)\n")
	} else {
		for _, p := range in.Projects {
			fmt.Fprintf(&b, "- id=%s name=%s", p.ID, p.Name)
			if len(p.Packages) > 0 {
				fmt.Fprintf(&b, " packages=%s", strings.Join(p.Packages, ","))
			}
			if len(p.URLPatterns) > 0 {
				fmt.Fprintf(&b, " urls=%s", strings.Join(p.URLPatterns, ","))
			}
			if len(p.WindowPatterns) > 0 {
				fmt.Fprintf(&b, " windows=%s", strings.Join(p.WindowPatterns, ","))
			}
			if strings.TrimSpace(p.VisualHint) != "" {
				fmt.Fprintf(&b, " visual_hint=%q", p.VisualHint)
			}
			b.WriteByte('\n')
		}
	}

	b.WriteString("\n## Deterministic Match Hint\n")
	if match != nil {
		fmt.Fprintf(&b, "Matched project_id=%q via %s.\n", match.ID, matchReason)
	} else {
		b.WriteString("No deterministic project match.\n")
	}

	b.WriteString("\n## Capture Metadata\n")
	if in.Metadata.Device != "" {
		fmt.Fprintf(&b, "device: %s\n", in.Metadata.Device)
	}
	if in.Metadata.TriggerMode != "" {
		fmt.Fprintf(&b, "trigger_mode: %s\n", in.Metadata.TriggerMode)
	}
	if in.Metadata.PackageName != "" {
		fmt.Fprintf(&b, "package_name: %s\n", in.Metadata.PackageName)
	}
	if in.Metadata.ActivityName != "" {
		fmt.Fprintf(&b, "activity_name: %s\n", in.Metadata.ActivityName)
	}
	if in.Metadata.URL != "" {
		fmt.Fprintf(&b, "url: %s\n", in.Metadata.URL)
	}
	if in.Metadata.WindowTitle != "" {
		fmt.Fprintf(&b, "window_title: %s\n", in.Metadata.WindowTitle)
	}
	if in.Metadata.ProjectHint != "" {
		fmt.Fprintf(&b, "project_hint: %s\n", in.Metadata.ProjectHint)
	}

	visible := DedupeStrings(in.Metadata.VisibleText)
	if len(visible) > 0 {
		b.WriteString("\n## Visible UI Text\n")
		for _, line := range visible {
			fmt.Fprintf(&b, "- %s\n", line)
		}
	}

	b.WriteString("\n## Transcript\n")
	if strings.TrimSpace(in.Transcript) != "" {
		b.WriteString(strings.TrimSpace(in.Transcript))
		b.WriteByte('\n')
	} else {
		b.WriteString("(empty transcript)\n")
	}

	if len(in.FollowUps) > 0 {
		b.WriteString("\n## Follow-Up Replies\n")
		for _, fu := range in.FollowUps {
			fmt.Fprintf(&b, "- [%s] %s\n", fu.CreatedAt, strings.TrimSpace(fu.Text))
		}
	}

	return b.String()
}

// DedupeStrings trims, drops empty entries, and deduplicates strings while preserving order.
func DedupeStrings(items []string) []string {
	seen := make(map[string]struct{}, len(items))
	out := make([]string, 0, len(items))
	for _, raw := range items {
		s := strings.TrimSpace(raw)
		if s == "" {
			continue
		}
		if _, ok := seen[s]; ok {
			continue
		}
		seen[s] = struct{}{}
		out = append(out, s)
	}
	return out
}

func encodeImageDataURL(path string) (string, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return "", err
	}
	mime := detectImageMIME(path, data)
	return "data:" + mime + ";base64," + base64.StdEncoding.EncodeToString(data), nil
}

func detectImageMIME(path string, data []byte) string {
	switch strings.ToLower(filepath.Ext(path)) {
	case ".webp":
		return "image/webp"
	case ".png":
		return "image/png"
	case ".jpg", ".jpeg":
		return "image/jpeg"
	default:
		return http.DetectContentType(data)
	}
}

func stripCodeFence(s string) string {
	trimmed := strings.TrimSpace(s)
	if strings.HasPrefix(trimmed, "```") {
		if idx := strings.IndexByte(trimmed, '\n'); idx >= 0 {
			trimmed = trimmed[idx+1:]
		} else {
			trimmed = strings.TrimPrefix(trimmed, "```")
		}
		if end := strings.LastIndex(trimmed, "```"); end >= 0 {
			trimmed = trimmed[:end]
		}
		trimmed = strings.TrimSpace(trimmed)
	}
	return trimmed
}
