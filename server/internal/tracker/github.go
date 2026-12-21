package tracker

import (
	"bytes"
	"context"
	"fmt"
	"os/exec"
	"strconv"
	"strings"

	"github.com/mirza-src/cue/server/internal/config"
	"github.com/mirza-src/cue/server/internal/store"
)

// IssueRef identifies a created tracker issue.
type IssueRef struct {
	Number int    `json:"number"`
	URL    string `json:"url"`
}

// IssueTracker creates issues and draft pull requests for triaged captures.
type IssueTracker interface {
	CreateIssue(ctx context.Context, repo, title, body string, labels []string) (IssueRef, error)
	CreateDraftPR(ctx context.Context, workDir, repo, headBranch, baseBranch, title, body string) (string, error)
}

// GHTracker implements IssueTracker using the GitHub CLI (gh).
type GHTracker struct {
	GHBin string
}

// NewGH creates a GHTracker with default binary fallback.
func NewGH(ghBin string) *GHTracker {
	bin := strings.TrimSpace(ghBin)
	if bin == "" {
		bin = config.DefaultGHBin
	}
	return &GHTracker{GHBin: bin}
}

// CreateIssue creates a GitHub issue via `gh issue create`.
func (g *GHTracker) CreateIssue(ctx context.Context, repo, title, body string, labels []string) (IssueRef, error) {
	bin := strings.TrimSpace(g.GHBin)
	if bin == "" {
		bin = config.DefaultGHBin
	}
	args := []string{
		"issue", "create",
		"--repo", repo,
		"--title", title,
		"--body", body,
	}
	for _, label := range labels {
		if l := strings.TrimSpace(label); l != "" {
			args = append(args, "--label", l)
		}
	}
	cmd := exec.CommandContext(ctx, bin, args...)
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		detail := strings.TrimSpace(stderr.String())
		if detail == "" {
			detail = strings.TrimSpace(stdout.String())
		}
		return IssueRef{}, fmt.Errorf("gh issue create: %w: %.1000s", err, detail)
	}
	url := lastNonEmptyLine(stdout.String())
	if url == "" {
		return IssueRef{}, fmt.Errorf("gh issue create: empty output")
	}
	return IssueRef{
		Number: parseIssueNumber(url),
		URL:    url,
	}, nil
}

// CreateDraftPR opens a draft pull request via `gh pr create --draft`.
func (g *GHTracker) CreateDraftPR(ctx context.Context, workDir, repo, headBranch, baseBranch, title, body string) (string, error) {
	bin := strings.TrimSpace(g.GHBin)
	if bin == "" {
		bin = config.DefaultGHBin
	}
	args := []string{
		"pr", "create",
		"--draft",
		"--repo", repo,
		"--head", headBranch,
		"--base", baseBranch,
		"--title", title,
		"--body", body,
	}
	cmd := exec.CommandContext(ctx, bin, args...)
	if strings.TrimSpace(workDir) != "" {
		cmd.Dir = workDir
	}
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		detail := strings.TrimSpace(stderr.String())
		if detail == "" {
			detail = strings.TrimSpace(stdout.String())
		}
		return "", fmt.Errorf("gh pr create: %w: %.1000s", err, detail)
	}
	url := lastNonEmptyLine(stdout.String())
	if url == "" {
		return "", fmt.Errorf("gh pr create: empty output")
	}
	return url, nil
}

// FormatIssueBody formats a privacy-safe, text-only GitHub issue body.
// Raw screenshots and audio are never embedded or uploaded.
func FormatIssueBody(capture *store.Capture, project config.ProjectConfig, ticket store.Ticket, publicBaseURL string) string {
	var b strings.Builder

	if strings.TrimSpace(ticket.Summary) != "" {
		b.WriteString("## Summary\n\n")
		b.WriteString(strings.TrimSpace(ticket.Summary))
		b.WriteString("\n\n")
	}

	if strings.TrimSpace(ticket.Problem) != "" {
		b.WriteString("## Problem\n\n")
		b.WriteString(strings.TrimSpace(ticket.Problem))
		b.WriteString("\n\n")
	}

	if strings.TrimSpace(ticket.ExpectedBehavior) != "" {
		b.WriteString("## Expected Behavior\n\n")
		b.WriteString(strings.TrimSpace(ticket.ExpectedBehavior))
		b.WriteString("\n\n")
	}

	if strings.TrimSpace(ticket.ScreenContext) != "" {
		b.WriteString("## Screen Context\n\n")
		b.WriteString(strings.TrimSpace(ticket.ScreenContext))
		b.WriteString("\n\n")
	}

	if capture != nil && strings.TrimSpace(capture.Transcript) != "" {
		b.WriteString("## Transcript\n\n> ")
		b.WriteString(strings.ReplaceAll(strings.TrimSpace(capture.Transcript), "\n", "\n> "))
		b.WriteString("\n\n")
	}

	if capture != nil && len(capture.FollowUps) > 0 {
		b.WriteString("## Follow-Ups\n\n")
		for _, fu := range capture.FollowUps {
			fmt.Fprintf(&b, "- %s\n", strings.TrimSpace(fu.Text))
		}
		b.WriteByte('\n')
	}

	if capture != nil && capture.HasScreenshot && strings.TrimSpace(publicBaseURL) != "" {
		filename := strings.TrimSpace(capture.ScreenshotFilename)
		if filename == "" {
			filename = "screen.webp"
		}
		assetURL := strings.TrimRight(strings.TrimSpace(publicBaseURL), "/") + "/api/v1/assets/" + capture.ID + "/" + filename
		b.WriteString("## Screenshot\n\n")
		fmt.Fprintf(&b, "[View screenshot (tailnet-only)](%s)\n\n", assetURL)
	}

	b.WriteString("## Details\n\n")
	if capture != nil {
		fmt.Fprintf(&b, "- Capture ID: `%s`\n", capture.ID)
		if capture.Metadata.Device != "" {
			fmt.Fprintf(&b, "- Device: `%s`\n", capture.Metadata.Device)
		}
		if capture.Metadata.TriggerMode != "" {
			fmt.Fprintf(&b, "- Trigger: `%s`\n", capture.Metadata.TriggerMode)
		}
		if capture.Metadata.PackageName != "" {
			fmt.Fprintf(&b, "- Package: `%s`\n", capture.Metadata.PackageName)
		}
		if capture.Metadata.URL != "" {
			fmt.Fprintf(&b, "- URL: `%s`\n", capture.Metadata.URL)
		}
		if capture.Metadata.WindowTitle != "" {
			fmt.Fprintf(&b, "- Window: `%s`\n", capture.Metadata.WindowTitle)
		}
	}
	if project.ID != "" {
		fmt.Fprintf(&b, "- Project: `%s`\n", project.ID)
	}
	if ticket.Scope != "" {
		fmt.Fprintf(&b, "- Scope: `%s`\n", ticket.Scope)
	}
	fmt.Fprintf(&b, "- Confidence: `%.2f`\n", ticket.Confidence)

	return strings.TrimSpace(b.String()) + "\n"
}

// FormatPRBody formats a concise, text-only draft pull request description.
func FormatPRBody(capture *store.Capture, ticket store.Ticket, issue IssueRef, publicBaseURL string) string {
	var b strings.Builder
	if strings.TrimSpace(ticket.Summary) != "" {
		b.WriteString(strings.TrimSpace(ticket.Summary))
		b.WriteString("\n\n")
	}
	if issue.Number > 0 {
		fmt.Fprintf(&b, "Closes #%d\n\n", issue.Number)
	} else if strings.TrimSpace(issue.URL) != "" {
		fmt.Fprintf(&b, "Issue: %s\n\n", issue.URL)
	}
	if capture != nil && capture.HasScreenshot && strings.TrimSpace(publicBaseURL) != "" {
		filename := strings.TrimSpace(capture.ScreenshotFilename)
		if filename == "" {
			filename = "screen.webp"
		}
		assetURL := strings.TrimRight(strings.TrimSpace(publicBaseURL), "/") + "/api/v1/assets/" + capture.ID + "/" + filename
		fmt.Fprintf(&b, "Screenshot (tailnet-only): %s\n\n", assetURL)
	}
	if capture != nil {
		fmt.Fprintf(&b, "Automated draft fix generated from cue capture `%s`.\n", capture.ID)
	}
	return strings.TrimSpace(b.String()) + "\n"
}

func lastNonEmptyLine(s string) string {
	lines := strings.Split(s, "\n")
	for i := len(lines) - 1; i >= 0; i-- {
		if trimmed := strings.TrimSpace(lines[i]); trimmed != "" {
			return trimmed
		}
	}
	return ""
}

func parseIssueNumber(url string) int {
	trimmed := strings.TrimRight(strings.TrimSpace(url), "/")
	idx := strings.LastIndexByte(trimmed, '/')
	if idx < 0 || idx+1 >= len(trimmed) {
		return 0
	}
	n, err := strconv.Atoi(trimmed[idx+1:])
	if err != nil {
		return 0
	}
	return n
}
