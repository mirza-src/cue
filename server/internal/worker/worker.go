package worker

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
	"unicode"

	"github.com/mirza-src/cue/server/internal/config"
	"github.com/mirza-src/cue/server/internal/store"
	"github.com/mirza-src/cue/server/internal/tracker"
	"github.com/mirza-src/cue/server/internal/triage"
)

// CodingAgent runs a headless coding agent inside a target working directory.
type CodingAgent interface {
	Run(ctx context.Context, dir, prompt string) (string, error)
}

// NewAgent builds a CodingAgent from configuration.
func NewAgent(cfg config.AgentConfig) (CodingAgent, error) {
	kind := strings.ToLower(strings.TrimSpace(cfg.Kind))
	if kind == "" {
		kind = config.DefaultAgentKind
	}
	timeout := time.Duration(cfg.TimeoutSeconds) * time.Second
	if timeout <= 0 {
		timeout = time.Duration(config.DefaultAgentTimeout) * time.Second
	}
	bin := cfg.EffectiveBin()
	model := strings.TrimSpace(cfg.Model)

	switch kind {
	case "agy":
		return &agyAgent{bin: bin, model: model, timeout: timeout}, nil
	case "claude":
		return &claudeAgent{bin: bin, model: model, timeout: timeout}, nil
	case "opencode":
		return &opencodeAgent{bin: bin, model: model, timeout: timeout}, nil
	case "command":
		if strings.TrimSpace(cfg.Command) == "" {
			return nil, fmt.Errorf("agent command is required when kind=command")
		}
		return &commandAgent{cmd: cfg.Command, timeout: timeout}, nil
	default:
		return nil, fmt.Errorf("unknown agent kind %q (expected agy, claude, opencode, or command)", kind)
	}
}

type agyUserEvent struct {
	Event   string         `json:"event"`
	Message agyUserMessage `json:"message"`
}

type agyUserMessage struct {
	Content string `json:"content"`
}

type agyStreamEvent struct {
	Event  string           `json:"event"`
	Result *agyStreamResult `json:"result"`
}

type agyStreamResult struct {
	Status   string `json:"status"`
	Response string `json:"response"`
	Error    string `json:"error"`
}

type agyAgent struct {
	bin     string
	model   string
	timeout time.Duration
}

func (a *agyAgent) Run(ctx context.Context, dir, prompt string) (string, error) {
	if a.timeout > 0 {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, a.timeout)
		defer cancel()
	}
	args := []string{
		"--input-format", "stream-json",
		"--output-format", "stream-json",
		"--mode", "accept-edits",
		"--disable-slash-commands",
	}
	if a.model != "" {
		args = append(args, "--model", a.model)
	}
	payload, err := json.Marshal(agyUserEvent{
		Event:   "user",
		Message: agyUserMessage{Content: prompt},
	})
	if err != nil {
		return "", fmt.Errorf("agy: encode prompt: %w", err)
	}
	payload = append(payload, '\n')

	cmd := exec.CommandContext(ctx, a.bin, args...)
	cmd.Dir = dir
	cmd.Stdin = bytes.NewReader(payload)
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr

	runErr := cmd.Run()
	res, ok := parseAgyStream(stdout.Bytes())
	if runErr != nil {
		detail := strings.TrimSpace(stderr.String())
		if ok && res.Error != "" {
			if detail != "" {
				detail = res.Error + " (" + detail + ")"
			} else {
				detail = res.Error
			}
		}
		if detail == "" {
			detail = strings.TrimSpace(stdout.String())
		}
		return "", fmt.Errorf("agy: %w: %.1000s", runErr, detail)
	}
	if !ok {
		return "", fmt.Errorf("agy: missing result event: %.1000s", strings.TrimSpace(stderr.String()+stdout.String()))
	}
	if res.Status != "SUCCESS" {
		return "", fmt.Errorf("agy: status %s: %.1000s", res.Status, res.Error)
	}
	return res.Response, nil
}

func parseAgyStream(data []byte) (agyStreamResult, bool) {
	var last agyStreamResult
	found := false
	r := bufio.NewReader(bytes.NewReader(data))
	for {
		line, err := r.ReadBytes('\n')
		trimmed := bytes.TrimSpace(line)
		if len(trimmed) > 0 {
			var ev agyStreamEvent
			if json.Unmarshal(trimmed, &ev) == nil && ev.Event == "result" && ev.Result != nil {
				last = *ev.Result
				found = true
			}
		}
		if err == io.EOF {
			break
		}
		if err != nil {
			break
		}
	}
	return last, found
}

type claudeAgent struct {
	bin     string
	model   string
	timeout time.Duration
}

func (c *claudeAgent) Run(ctx context.Context, dir, prompt string) (string, error) {
	if c.timeout > 0 {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, c.timeout)
		defer cancel()
	}
	args := []string{
		"-p",
		"--permission-mode", "acceptEdits",
		"--output-format", "text",
	}
	if c.model != "" {
		args = append(args, "--model", c.model)
	}
	cmd := exec.CommandContext(ctx, c.bin, args...)
	cmd.Dir = dir
	cmd.Stdin = strings.NewReader(prompt)
	out, err := cmd.CombinedOutput()
	if err != nil {
		return "", fmt.Errorf("claude: %w: %.1000s", err, strings.TrimSpace(string(out)))
	}
	return strings.TrimSpace(string(out)), nil
}

type opencodeAgent struct {
	bin     string
	model   string
	timeout time.Duration
}

func (o *opencodeAgent) Run(ctx context.Context, dir, prompt string) (string, error) {
	if o.timeout > 0 {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, o.timeout)
		defer cancel()
	}
	args := []string{"run"}
	if o.model != "" {
		args = append(args, "--model", o.model)
	}
	args = append(args, prompt)
	cmd := exec.CommandContext(ctx, o.bin, args...)
	cmd.Dir = dir
	out, err := cmd.CombinedOutput()
	if err != nil {
		return "", fmt.Errorf("opencode: %w: %.1000s", err, strings.TrimSpace(string(out)))
	}
	return strings.TrimSpace(string(out)), nil
}

type commandAgent struct {
	cmd     string
	timeout time.Duration
}

func (c *commandAgent) Run(ctx context.Context, dir, prompt string) (string, error) {
	if c.timeout > 0 {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, c.timeout)
		defer cancel()
	}
	tmp, err := os.CreateTemp("", "cue-prompt-*.md")
	if err != nil {
		return "", fmt.Errorf("create prompt file: %w", err)
	}
	promptFile := tmp.Name()
	defer func() { _ = os.Remove(promptFile) }()
	if _, err := tmp.WriteString(prompt); err != nil {
		_ = tmp.Close()
		return "", fmt.Errorf("write prompt file: %w", err)
	}
	if err := tmp.Close(); err != nil {
		return "", fmt.Errorf("close prompt file: %w", err)
	}

	cmd := exec.CommandContext(ctx, "sh", "-c", c.cmd)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "CUE_PROMPT_FILE="+promptFile, "CUE_WORK_DIR="+dir)
	out, err := cmd.CombinedOutput()
	if err != nil {
		return "", fmt.Errorf("agent command: %w: %.1000s", err, strings.TrimSpace(string(out)))
	}
	return strings.TrimSpace(string(out)), nil
}

// FixResult captures the outcome of an isolated worker execution.
type FixResult struct {
	Branch     string
	CommitHash string
	PRURL      string
	WorkDir    string
	Verified   bool
	Retried    bool
	AgentLog   string
}

// Runner executes coding-agent fixes inside isolated git clones under DataDir.
type Runner struct {
	DataDir       string
	Agent         CodingAgent
	Tracker       tracker.IssueTracker
	GitHubEnabled bool
	GitBin        string
	PublicBaseURL string
}

// ExecuteFix clones the repository into an isolated worktree directory outside
// project.RepoPath, runs the coding agent, verifies changes (retrying once on
// failure), commits with a single-line Conventional Commit, and optionally
// pushes and opens a draft PR.
func (r *Runner) ExecuteFix(
	ctx context.Context,
	capture *store.Capture,
	project config.ProjectConfig,
	ticket store.Ticket,
	issue tracker.IssueRef,
	screenshotPath string,
	workLogPath string,
) (FixResult, error) {
	if r.Agent == nil {
		return FixResult{}, fmt.Errorf("worker agent is not configured")
	}
	if capture == nil {
		return FixResult{}, fmt.Errorf("capture is required")
	}
	gitBin := strings.TrimSpace(r.GitBin)
	if gitBin == "" {
		gitBin = "git"
	}

	projectDirName := Slugify(project.ID)
	if projectDirName == "" {
		projectDirName = "default"
	}
	captureDirName := filepath.Base(capture.ID)
	if captureDirName == "" || captureDirName == "." || captureDirName == ".." || strings.ContainsAny(captureDirName, "/\\") {
		return FixResult{}, fmt.Errorf("invalid capture id %q", capture.ID)
	}

	workRoot := filepath.Join(r.DataDir, "worktrees", projectDirName)
	workDir := filepath.Join(workRoot, captureDirName)
	if err := os.MkdirAll(workRoot, 0o755); err != nil {
		return FixResult{}, fmt.Errorf("create worktree root: %w", err)
	}
	// Clean any stale directory from a previous attempt.
	if err := os.RemoveAll(workDir); err != nil {
		return FixResult{}, fmt.Errorf("clean stale worktree: %w", err)
	}

	repoSource, err := resolveRepoSource(project)
	if err != nil {
		return FixResult{}, err
	}

	if _, err := runGit(ctx, gitBin, "", "clone", "--no-hardlinks", repoSource, workDir); err != nil {
		return FixResult{}, fmt.Errorf("clone repo: %w", err)
	}

	branch := fmt.Sprintf("cue/%s-%s", capture.ID, Slugify(ticket.Title))
	if _, err := runGit(ctx, gitBin, workDir, "checkout", "-b", branch); err != nil {
		return FixResult{WorkDir: workDir, Branch: branch}, fmt.Errorf("create branch %q: %w", branch, err)
	}

	res := FixResult{
		Branch:  branch,
		WorkDir: workDir,
	}

	prompt := buildAgentPrompt(capture, project, ticket, issue, screenshotPath)
	var logBuf strings.Builder

	agentOut, err := r.Agent.Run(ctx, workDir, prompt)
	logBuf.WriteString("=== Agent Run 1 ===\n")
	logBuf.WriteString(agentOut)
	logBuf.WriteByte('\n')
	if err != nil {
		fmt.Fprintf(&logBuf, "ERROR: %v\n", err)
		writeLogBestEffort(workLogPath, logBuf.String())
		res.AgentLog = logBuf.String()
		return res, fmt.Errorf("agent run failed: %w", err)
	}

	if verifyCmd := strings.TrimSpace(project.VerifyCmd); verifyCmd != "" {
		verifyOut, vErr := runShell(ctx, workDir, verifyCmd)
		logBuf.WriteString("\n=== Verify Run 1 ===\n")
		logBuf.WriteString(verifyOut)
		logBuf.WriteByte('\n')
		if vErr != nil {
			res.Retried = true
			retryPrompt := buildRetryPrompt(prompt, verifyCmd, verifyOut, vErr)
			retryOut, rErr := r.Agent.Run(ctx, workDir, retryPrompt)
			logBuf.WriteString("\n=== Agent Run 2 (Verify Retry) ===\n")
			logBuf.WriteString(retryOut)
			logBuf.WriteByte('\n')
			if rErr != nil {
				fmt.Fprintf(&logBuf, "ERROR: %v\n", rErr)
				writeLogBestEffort(workLogPath, logBuf.String())
				res.AgentLog = logBuf.String()
				return res, fmt.Errorf("agent retry failed: %w", rErr)
			}

			verifyOut2, vErr2 := runShell(ctx, workDir, verifyCmd)
			logBuf.WriteString("\n=== Verify Run 2 ===\n")
			logBuf.WriteString(verifyOut2)
			logBuf.WriteByte('\n')
			if vErr2 != nil {
				fmt.Fprintf(&logBuf, "ERROR: %v\n", vErr2)
				writeLogBestEffort(workLogPath, logBuf.String())
				res.AgentLog = logBuf.String()
				return res, fmt.Errorf("verification failed after retry: %w", vErr2)
			}
		}
		res.Verified = true
	}

	writeLogBestEffort(workLogPath, logBuf.String())
	res.AgentLog = logBuf.String()

	statusOut, err := runGit(ctx, gitBin, workDir, "status", "--porcelain")
	if err != nil {
		return res, fmt.Errorf("git status: %w", err)
	}
	if strings.TrimSpace(statusOut) != "" {
		if _, err := runGit(ctx, gitBin, workDir, "add", "-A"); err != nil {
			return res, fmt.Errorf("git add: %w", err)
		}
		commitMsg := CommitMessage(ticket.Scope, ticket.Title)
		commitArgs := buildCommitArgs(ctx, gitBin, workDir, commitMsg)
		if _, err := runGit(ctx, gitBin, workDir, commitArgs...); err != nil {
			return res, fmt.Errorf("git commit: %w", err)
		}
		hash, err := runGit(ctx, gitBin, workDir, "rev-parse", "--short", "HEAD")
		if err == nil {
			res.CommitHash = strings.TrimSpace(hash)
		}
	}

	if r.GitHubEnabled && r.Tracker != nil && strings.TrimSpace(project.GitHubRepo) != "" && res.CommitHash != "" {
		pushRemote := ""
		originURL, _ := runGit(ctx, gitBin, workDir, "remote", "get-url", "origin")
		originURL = strings.TrimSpace(originURL)
		if isGitHubRemote(originURL) {
			pushRemote = "origin"
		} else if strings.TrimSpace(project.RepoPath) != "" {
			if srcOrigin, err := runGit(ctx, gitBin, project.RepoPath, "remote", "get-url", "origin"); err == nil {
				srcOrigin = strings.TrimSpace(srcOrigin)
				if isGitHubRemote(srcOrigin) {
					if _, setErr := runGit(ctx, gitBin, workDir, "remote", "set-url", "origin", srcOrigin); setErr == nil {
						pushRemote = "origin"
					}
				}
			}
		}

		if pushRemote != "" {
			if _, err := runGit(ctx, gitBin, workDir, "push", "-u", pushRemote, branch); err != nil {
				return res, fmt.Errorf("git push: %w", err)
			}
			baseBranch := strings.TrimSpace(project.DefaultBranch)
			if baseBranch == "" {
				baseBranch = config.DefaultBranch
			}
			prTitle := CommitMessage(ticket.Scope, ticket.Title)
			prBody := tracker.FormatPRBody(capture, ticket, issue, r.PublicBaseURL)
			prURL, err := r.Tracker.CreateDraftPR(ctx, workDir, project.GitHubRepo, branch, baseBranch, prTitle, prBody)
			if err != nil {
				return res, fmt.Errorf("create draft pr: %w", err)
			}
			res.PRURL = prURL
		}
	}

	_ = os.RemoveAll(workDir)
	return res, nil
}

func resolveRepoSource(project config.ProjectConfig) (string, error) {
	if rp := strings.TrimSpace(project.RepoPath); rp != "" {
		if info, err := os.Stat(rp); err == nil && info.IsDir() {
			return rp, nil
		}
	}
	if gh := strings.TrimSpace(project.GitHubRepo); gh != "" {
		return "https://github.com/" + strings.TrimPrefix(strings.TrimSuffix(gh, ".git"), "/") + ".git", nil
	}
	return "", fmt.Errorf("project %q has no valid repo_path or github_repo", project.ID)
}

func isGitHubRemote(remoteURL string) bool {
	lower := strings.ToLower(strings.TrimSpace(remoteURL))
	return strings.Contains(lower, "github.com")
}

func buildCommitArgs(ctx context.Context, gitBin, dir, msg string) []string {
	var args []string
	if name, err := runGit(ctx, gitBin, dir, "config", "user.name"); err != nil || strings.TrimSpace(name) == "" {
		args = append(args, "-c", "user.name=cue")
	}
	if email, err := runGit(ctx, gitBin, dir, "config", "user.email"); err != nil || strings.TrimSpace(email) == "" {
		args = append(args, "-c", "user.email=cue@localhost")
	}
	args = append(args, "commit", "-m", msg)
	return args
}

func buildAgentPrompt(capture *store.Capture, project config.ProjectConfig, ticket store.Ticket, issue tracker.IssueRef, screenshotPath string) string {
	var b strings.Builder
	b.WriteString("You are fixing an issue reported via voice and screenshot feedback.\n")
	b.WriteString("Implement the minimal, clean fix in this repository.\n")
	b.WriteString("Do NOT run git commit or git push; the caller will verify, commit, and open a draft PR.\n\n")

	fmt.Fprintf(&b, "## Ticket\n- Title: %s\n", strings.TrimSpace(ticket.Title))
	if project.ID != "" {
		fmt.Fprintf(&b, "- Project: %s\n", project.ID)
	}
	if ticket.Scope != "" {
		fmt.Fprintf(&b, "- Scope: %s\n", ticket.Scope)
	}
	if issue.URL != "" {
		fmt.Fprintf(&b, "- Issue: %s\n", issue.URL)
	}
	fmt.Fprintf(&b, "- Suggested commit: %s\n", CommitMessage(ticket.Scope, ticket.Title))
	if strings.TrimSpace(ticket.Summary) != "" {
		fmt.Fprintf(&b, "\n### Summary\n%s\n", strings.TrimSpace(ticket.Summary))
	}
	if strings.TrimSpace(ticket.Problem) != "" {
		fmt.Fprintf(&b, "\n### Problem\n%s\n", strings.TrimSpace(ticket.Problem))
	}
	if strings.TrimSpace(ticket.ExpectedBehavior) != "" {
		fmt.Fprintf(&b, "\n### Expected Behavior\n%s\n", strings.TrimSpace(ticket.ExpectedBehavior))
	}
	if strings.TrimSpace(ticket.ScreenContext) != "" {
		fmt.Fprintf(&b, "\n### Screen Context\n%s\n", strings.TrimSpace(ticket.ScreenContext))
	}

	if capture != nil {
		if strings.TrimSpace(capture.Transcript) != "" {
			fmt.Fprintf(&b, "\n## User Transcript\n%s\n", strings.TrimSpace(capture.Transcript))
		}
		if len(capture.FollowUps) > 0 {
			b.WriteString("\n## Follow-Up Replies\n")
			for _, fu := range capture.FollowUps {
				fmt.Fprintf(&b, "- %s\n", strings.TrimSpace(fu.Text))
			}
		}
		visible := triage.DedupeStrings(capture.Metadata.VisibleText)
		if len(visible) > 0 {
			b.WriteString("\n## Visible UI Text\n")
			for _, line := range visible {
				fmt.Fprintf(&b, "- %s\n", line)
			}
		}
	}

	if strings.TrimSpace(screenshotPath) != "" {
		fmt.Fprintf(&b, "\n## Screenshot Path\nLocal screenshot file: %s\n", screenshotPath)
	}

	if strings.TrimSpace(project.VerifyCmd) != "" {
		fmt.Fprintf(&b, "\n## Verification Command\nAfter your edit, the runner executes: `%s`\n", strings.TrimSpace(project.VerifyCmd))
	}

	return b.String()
}

func buildRetryPrompt(originalPrompt, verifyCmd, verifyOut string, verifyErr error) string {
	var b strings.Builder
	b.WriteString(originalPrompt)
	b.WriteString("\n## Verification Failed (Retry)\n")
	fmt.Fprintf(&b, "Command: `%s`\nError: %v\n", verifyCmd, verifyErr)
	trimmed := strings.TrimSpace(verifyOut)
	if len(trimmed) > 4000 {
		trimmed = trimmed[len(trimmed)-4000:]
	}
	if trimmed != "" {
		b.WriteString("\nOutput:\n```\n")
		b.WriteString(trimmed)
		b.WriteString("\n```\n")
	}
	b.WriteString("\nPlease fix the verification failure without committing or pushing.\n")
	return b.String()
}

func runGit(ctx context.Context, gitBin, dir string, args ...string) (string, error) {
	cmd := exec.CommandContext(ctx, gitBin, args...)
	if dir != "" {
		cmd.Dir = dir
	}
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		detail := strings.TrimSpace(stderr.String())
		if detail == "" {
			detail = strings.TrimSpace(stdout.String())
		}
		return stdout.String(), fmt.Errorf("%s %s: %w: %.1000s", gitBin, strings.Join(args, " "), err, detail)
	}
	return stdout.String(), nil
}

func runShell(ctx context.Context, dir, shellCmd string) (string, error) {
	cmd := exec.CommandContext(ctx, "sh", "-c", shellCmd)
	cmd.Dir = dir
	out, err := cmd.CombinedOutput()
	return string(out), err
}

func writeLogBestEffort(path, content string) {
	if strings.TrimSpace(path) == "" {
		return
	}
	_ = os.MkdirAll(filepath.Dir(path), 0o755)
	_ = os.WriteFile(path, []byte(content), 0o644)
}

// Slugify converts arbitrary text into a lowercase hyphenated slug (max 40 chars).
func Slugify(s string) string {
	var b strings.Builder
	lastDash := false
	for _, r := range strings.ToLower(strings.TrimSpace(s)) {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') {
			b.WriteRune(r)
			lastDash = false
		} else if !lastDash && b.Len() > 0 {
			b.WriteByte('-')
			lastDash = true
		}
		if b.Len() >= 40 {
			break
		}
	}
	out := strings.Trim(b.String(), "-")
	if out == "" {
		return "fix"
	}
	return out
}

// CommitMessage formats a single-line Conventional Commit capped at 72 characters.
func CommitMessage(scope, title string) string {
	rawScope := strings.ToLower(strings.TrimSpace(scope))
	kind := "fix"
	if rawScope == "feat" || rawScope == "feature" {
		kind = "feat"
	}

	var scopeBuf strings.Builder
	for _, r := range rawScope {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') || r == '-' || r == '_' {
			scopeBuf.WriteRune(r)
		}
	}
	cleanScope := scopeBuf.String()

	prefix := kind + ": "
	if cleanScope != "" {
		prefix = kind + "(" + cleanScope + "): "
	}

	cleanTitle := collapseWhitespace(title)
	cleanTitle = strings.TrimRight(cleanTitle, ".")
	if cleanTitle == "" {
		cleanTitle = "apply capture feedback"
	}

	msg := prefix + cleanTitle
	if len(msg) > 72 {
		limit := 72
		if len(prefix) >= limit {
			return msg[:limit]
		}
		msg = strings.TrimRight(msg[:limit], " -,:;")
	}
	return msg
}

func collapseWhitespace(s string) string {
	var b strings.Builder
	inSpace := true
	for _, r := range s {
		if unicode.IsSpace(r) {
			if !inSpace {
				b.WriteByte(' ')
				inSpace = true
			}
			continue
		}
		b.WriteRune(r)
		inSpace = false
	}
	return strings.TrimSpace(b.String())
}
