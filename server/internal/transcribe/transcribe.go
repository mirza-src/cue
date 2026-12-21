package transcribe

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"github.com/mirza-src/cue/server/internal/config"
)

// Transcriber converts a local audio file into text.
type Transcriber interface {
	Transcribe(ctx context.Context, audioPath string) (string, error)
}

// New constructs a Transcriber from configuration.
func New(cfg config.TranscribeConfig) Transcriber {
	timeout := time.Duration(cfg.TimeoutSeconds) * time.Second
	if timeout <= 0 {
		timeout = time.Duration(config.DefaultTranscribeTime) * time.Second
	}
	switch strings.ToLower(strings.TrimSpace(cfg.Backend)) {
	case "llm-api":
		return &LLMAPI{
			BaseURL:   cfg.BaseURL,
			APIKeyEnv: cfg.APIKeyEnv,
			Model:     cfg.Model,
			Timeout:   timeout,
		}
	case "command":
		return &Command{
			Cmd:     cfg.Command,
			Timeout: timeout,
		}
	default:
		return &WhisperCLI{
			WhisperBin:   cfg.WhisperBin,
			WhisperModel: cfg.WhisperModel,
			WhisperArgs:  append([]string(nil), cfg.WhisperArgs...),
			FFmpegBin:    cfg.FFmpegBin,
			Timeout:      timeout,
		}
	}
}

// WhisperCLI transcribes audio using local whisper-cli (with ffmpeg conversion when needed).
type WhisperCLI struct {
	WhisperBin   string
	WhisperModel string
	WhisperArgs  []string
	FFmpegBin    string
	Timeout      time.Duration
}

// Transcribe converts non-WAV audio via ffmpeg and runs whisper-cli.
func (w *WhisperCLI) Transcribe(ctx context.Context, audioPath string) (string, error) {
	if w.Timeout > 0 {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, w.Timeout)
		defer cancel()
	}

	wavPath := audioPath
	if !strings.EqualFold(filepath.Ext(audioPath), ".wav") {
		tmp, err := os.CreateTemp("", "cue-audio-*.wav")
		if err != nil {
			return "", fmt.Errorf("create temp wav: %w", err)
		}
		tmpWav := tmp.Name()
		_ = tmp.Close()
		defer func() { _ = os.Remove(tmpWav) }()

		ffmpegBin := strings.TrimSpace(w.FFmpegBin)
		if ffmpegBin == "" {
			ffmpegBin = config.DefaultFFmpegBin
		}
		ff := exec.CommandContext(ctx, ffmpegBin, "-y", "-i", audioPath, "-ar", "16000", "-ac", "1", "-c:a", "pcm_s16le", tmpWav)
		if out, err := ff.CombinedOutput(); err != nil {
			return "", fmt.Errorf("ffmpeg convert: %w: %.1000s", err, strings.TrimSpace(string(out)))
		}
		wavPath = tmpWav
	}

	whisperBin := strings.TrimSpace(w.WhisperBin)
	if whisperBin == "" {
		whisperBin = config.DefaultWhisperBin
	}
	args := []string{}
	if strings.TrimSpace(w.WhisperModel) != "" {
		args = append(args, "-m", w.WhisperModel)
	}
	args = append(args, "-f", wavPath, "--no-timestamps")
	args = append(args, w.WhisperArgs...)

	cmd := exec.CommandContext(ctx, whisperBin, args...)
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		detail := strings.TrimSpace(stderr.String())
		if detail == "" {
			detail = strings.TrimSpace(stdout.String())
		}
		return "", fmt.Errorf("whisper-cli: %w: %.1000s", err, detail)
	}
	return strings.TrimSpace(stdout.String()), nil
}

// LLMAPI transcribes audio via an OpenAI-compatible /audio/transcriptions endpoint.
type LLMAPI struct {
	BaseURL   string
	APIKeyEnv string
	Model     string
	Timeout   time.Duration
	Client    *http.Client
}

// Transcribe uploads audioPath as multipart form data and parses {"text":"..."}.
func (l *LLMAPI) Transcribe(ctx context.Context, audioPath string) (string, error) {
	baseURL := strings.TrimRight(strings.TrimSpace(l.BaseURL), "/")
	if baseURL == "" {
		return "", fmt.Errorf("transcribe llm-api: base_url is required")
	}
	model := strings.TrimSpace(l.Model)
	if model == "" {
		model = config.DefaultTranscribeMod
	}

	f, err := os.Open(audioPath)
	if err != nil {
		return "", fmt.Errorf("open audio %q: %w", audioPath, err)
	}
	defer func() { _ = f.Close() }()

	var body bytes.Buffer
	mw := multipart.NewWriter(&body)
	if err := mw.WriteField("model", model); err != nil {
		return "", fmt.Errorf("write model field: %w", err)
	}
	part, err := mw.CreateFormFile("file", filepath.Base(audioPath))
	if err != nil {
		return "", fmt.Errorf("create file field: %w", err)
	}
	if _, err := io.Copy(part, f); err != nil {
		return "", fmt.Errorf("copy audio data: %w", err)
	}
	if err := mw.Close(); err != nil {
		return "", fmt.Errorf("close multipart writer: %w", err)
	}

	if l.Timeout > 0 {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, l.Timeout)
		defer cancel()
	}

	endpoint := baseURL + "/audio/transcriptions"
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, &body)
	if err != nil {
		return "", fmt.Errorf("build request: %w", err)
	}
	req.Header.Set("Content-Type", mw.FormDataContentType())
	if envName := strings.TrimSpace(l.APIKeyEnv); envName != "" {
		if key := strings.TrimSpace(os.Getenv(envName)); key != "" {
			req.Header.Set("Authorization", "Bearer "+key)
		}
	}

	client := l.Client
	if client == nil {
		client = &http.Client{Timeout: l.Timeout}
	}
	resp, err := client.Do(req)
	if err != nil {
		return "", fmt.Errorf("transcribe request: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()

	respBody, err := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	if err != nil {
		return "", fmt.Errorf("read response: %w", err)
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return "", fmt.Errorf("transcribe HTTP %d: %.500s", resp.StatusCode, strings.TrimSpace(string(respBody)))
	}

	var parsed struct {
		Text string `json:"text"`
	}
	if err := json.Unmarshal(respBody, &parsed); err != nil {
		return "", fmt.Errorf("parse transcribe response: %w", err)
	}
	return strings.TrimSpace(parsed.Text), nil
}

// Command transcribes audio by executing a shell command with CUE_AUDIO_PATH set.
type Command struct {
	Cmd     string
	Timeout time.Duration
}

// Transcribe executes the configured shell command and trims stdout.
func (c *Command) Transcribe(ctx context.Context, audioPath string) (string, error) {
	shellCmd := strings.TrimSpace(c.Cmd)
	if shellCmd == "" {
		return "", fmt.Errorf("transcribe command is empty")
	}
	if c.Timeout > 0 {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, c.Timeout)
		defer cancel()
	}
	cmd := exec.CommandContext(ctx, "sh", "-c", shellCmd)
	cmd.Env = append(os.Environ(), "CUE_AUDIO_PATH="+audioPath)
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		detail := strings.TrimSpace(stderr.String())
		if detail == "" {
			detail = strings.TrimSpace(stdout.String())
		}
		return "", fmt.Errorf("transcribe command: %w: %.1000s", err, detail)
	}
	return strings.TrimSpace(stdout.String()), nil
}
