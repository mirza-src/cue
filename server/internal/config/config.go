package config

import (
	"encoding/json"
	"fmt"
	"os"
	"strings"
)

const (
	DefaultListen         = "127.0.0.1:8787"
	DefaultDataDir        = "./data"
	DefaultLLMBaseURL     = "http://127.0.0.1/llm/v1"
	DefaultLLMModel       = "auto"
	DefaultVisionModel    = "qwen3.5-9b"
	DefaultLLMTimeout     = 120
	DefaultTranscribeMode = "whisper-cli"
	DefaultWhisperBin     = "whisper-cli"
	DefaultFFmpegBin      = "ffmpeg"
	DefaultTranscribeMod  = "whisper-1"
	DefaultTranscribeTime = 120
	DefaultAgentKind      = "agy"
	DefaultAgentTimeout   = 900
	DefaultMaxConcurrency = 2
	DefaultGHBin          = "gh"
	DefaultBranch         = "main"
	DefaultAutonomy       = "triage"
)

// Config holds the full cue server configuration.
type Config struct {
	Listen        string           `json:"listen"`
	DataDir       string           `json:"data_dir"`
	PublicBaseURL string           `json:"public_base_url"`
	Auth          AuthConfig       `json:"auth"`
	LLM           LLMConfig        `json:"llm"`
	Transcribe    TranscribeConfig `json:"transcribe"`
	Agent         AgentConfig      `json:"agent"`
	GitHub        GitHubConfig     `json:"github"`
	Notify        NotifyConfig     `json:"notify"`
	Projects      []ProjectConfig  `json:"projects"`
}

// AuthConfig configures bearer-token authentication.
type AuthConfig struct {
	BearerTokenEnv string `json:"bearer_token_env"`
}

// LLMConfig configures the OpenAI-compatible triage endpoint.
type LLMConfig struct {
	BaseURL        string `json:"base_url"`
	APIKeyEnv      string `json:"api_key_env"`
	Model          string `json:"model"`
	VisionModel    string `json:"vision_model"`
	TimeoutSeconds int    `json:"timeout_seconds"`
}

// TranscribeConfig configures audio transcription.
type TranscribeConfig struct {
	Backend        string   `json:"backend"`
	WhisperBin     string   `json:"whisper_bin"`
	WhisperModel   string   `json:"whisper_model"`
	WhisperArgs    []string `json:"whisper_args"`
	FFmpegBin      string   `json:"ffmpeg_bin"`
	BaseURL        string   `json:"base_url"`
	APIKeyEnv      string   `json:"api_key_env"`
	Model          string   `json:"model"`
	Command        string   `json:"command"`
	TimeoutSeconds int      `json:"timeout_seconds"`
}

// AgentConfig configures the headless coding agent worker.
type AgentConfig struct {
	Kind           string `json:"kind"`
	Bin            string `json:"bin"`
	Model          string `json:"model"`
	Command        string `json:"command"`
	TimeoutSeconds int    `json:"timeout_seconds"`
	MaxConcurrency int    `json:"max_concurrency"`
}

// EffectiveBin returns the configured binary path or the default name for Kind.
func (a AgentConfig) EffectiveBin() string {
	if b := strings.TrimSpace(a.Bin); b != "" {
		return b
	}
	kind := strings.TrimSpace(a.Kind)
	if kind == "" {
		return DefaultAgentKind
	}
	return kind
}

// GitHubConfig configures issue and draft PR creation via gh CLI.
type GitHubConfig struct {
	Enabled bool     `json:"enabled"`
	GHBin   string   `json:"gh_bin"`
	Labels  []string `json:"labels"`
}

// NotifyConfig configures status notifications.
type NotifyConfig struct {
	WebhookURL string `json:"webhook_url"`
	Command    string `json:"command"`
}

// ProjectConfig describes a target repository and routing rules.
type ProjectConfig struct {
	ID             string   `json:"id"`
	Name           string   `json:"name"`
	RepoPath       string   `json:"repo_path"`
	GitHubRepo     string   `json:"github_repo"`
	DefaultBranch  string   `json:"default_branch"`
	Packages       []string `json:"packages"`
	URLPatterns    []string `json:"url_patterns"`
	WindowPatterns []string `json:"window_patterns"`
	VisualHint     string   `json:"visual_hint"`
	VerifyCmd      string   `json:"verify_cmd"`
	Autonomy       string   `json:"autonomy"`
}

// Default returns a Config populated with default values.
func Default() *Config {
	cfg := &Config{}
	cfg.ApplyDefaults()
	return cfg
}

// Load reads a JSON config file from path and applies defaults.
// An empty path returns Default().
func Load(path string) (*Config, error) {
	if strings.TrimSpace(path) == "" {
		return Default(), nil
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("read config %q: %w", path, err)
	}
	cfg := &Config{}
	if err := json.Unmarshal(data, cfg); err != nil {
		return nil, fmt.Errorf("parse config %q: %w", path, err)
	}
	cfg.ApplyDefaults()
	return cfg, nil
}

// ApplyDefaults fills empty fields with default values.
func (c *Config) ApplyDefaults() {
	if strings.TrimSpace(c.Listen) == "" {
		c.Listen = DefaultListen
	}
	if strings.TrimSpace(c.DataDir) == "" {
		c.DataDir = DefaultDataDir
	}

	if strings.TrimSpace(c.LLM.BaseURL) == "" {
		c.LLM.BaseURL = DefaultLLMBaseURL
	}
	if strings.TrimSpace(c.LLM.Model) == "" {
		c.LLM.Model = DefaultLLMModel
	}
	if strings.TrimSpace(c.LLM.VisionModel) == "" {
		c.LLM.VisionModel = DefaultVisionModel
	}
	if c.LLM.TimeoutSeconds <= 0 {
		c.LLM.TimeoutSeconds = DefaultLLMTimeout
	}

	if strings.TrimSpace(c.Transcribe.Backend) == "" {
		c.Transcribe.Backend = DefaultTranscribeMode
	}
	if strings.TrimSpace(c.Transcribe.WhisperBin) == "" {
		c.Transcribe.WhisperBin = DefaultWhisperBin
	}
	if strings.TrimSpace(c.Transcribe.FFmpegBin) == "" {
		c.Transcribe.FFmpegBin = DefaultFFmpegBin
	}
	if strings.TrimSpace(c.Transcribe.Model) == "" {
		c.Transcribe.Model = DefaultTranscribeMod
	}
	if c.Transcribe.TimeoutSeconds <= 0 {
		c.Transcribe.TimeoutSeconds = DefaultTranscribeTime
	}

	if strings.TrimSpace(c.Agent.Kind) == "" {
		c.Agent.Kind = DefaultAgentKind
	}
	if c.Agent.TimeoutSeconds <= 0 {
		c.Agent.TimeoutSeconds = DefaultAgentTimeout
	}
	if c.Agent.MaxConcurrency <= 0 {
		c.Agent.MaxConcurrency = DefaultMaxConcurrency
	}

	if strings.TrimSpace(c.GitHub.GHBin) == "" {
		c.GitHub.GHBin = DefaultGHBin
	}
	if len(c.GitHub.Labels) == 0 {
		c.GitHub.Labels = []string{"cue"}
	}

	for i := range c.Projects {
		if strings.TrimSpace(c.Projects[i].DefaultBranch) == "" {
			c.Projects[i].DefaultBranch = DefaultBranch
		}
		if strings.TrimSpace(c.Projects[i].Autonomy) == "" {
			c.Projects[i].Autonomy = DefaultAutonomy
		}
	}
}

// EffectiveToken reads the bearer token from the configured environment variable.
func (c *Config) EffectiveToken() string {
	envName := strings.TrimSpace(c.Auth.BearerTokenEnv)
	if envName == "" {
		return ""
	}
	return strings.TrimSpace(os.Getenv(envName))
}

// FindProject looks up a project by ID (case-insensitive fallback).
func (c *Config) FindProject(id string) (ProjectConfig, bool) {
	needle := strings.TrimSpace(id)
	if needle == "" {
		return ProjectConfig{}, false
	}
	for _, p := range c.Projects {
		if p.ID == needle {
			return p, true
		}
	}
	for _, p := range c.Projects {
		if strings.EqualFold(p.ID, needle) {
			return p, true
		}
	}
	return ProjectConfig{}, false
}
