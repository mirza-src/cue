package worker

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/mirza-src/cue/server/internal/config"
	"github.com/mirza-src/cue/server/internal/store"
	"github.com/mirza-src/cue/server/internal/tracker"
)

func runTestGit(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", args...)
	if dir != "" {
		cmd.Dir = dir
	}
	cmd.Env = append(os.Environ(),
		"GIT_AUTHOR_NAME=tester",
		"GIT_AUTHOR_EMAIL=tester@example.com",
		"GIT_COMMITTER_NAME=tester",
		"GIT_COMMITTER_EMAIL=tester@example.com",
	)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v failed: %v\n%s", args, err, out)
	}
	return strings.TrimSpace(string(out))
}

func TestRunnerIsolatedWorktreeRetryAndCommit(t *testing.T) {
	tmp := t.TempDir()
	bareRepo := filepath.Join(tmp, "origin.git")
	sourceCheckout := filepath.Join(tmp, "synced-checkout")
	dataDir := filepath.Join(tmp, "data")
	binDir := filepath.Join(tmp, "bin")
	attemptFile := filepath.Join(tmp, "agent-attempts")

	if err := os.MkdirAll(binDir, 0o755); err != nil {
		t.Fatalf("mkdir binDir: %v", err)
	}

	// Create bare repo and separate source checkout.
	runTestGit(t, "", "init", "--bare", bareRepo)
	runTestGit(t, "", "clone", bareRepo, sourceCheckout)
	runTestGit(t, sourceCheckout, "checkout", "-b", "main")
	initialContent := "broken\n"
	if err := os.WriteFile(filepath.Join(sourceCheckout, "app.txt"), []byte(initialContent), 0o644); err != nil {
		t.Fatalf("write app.txt: %v", err)
	}
	runTestGit(t, sourceCheckout, "add", "app.txt")
	runTestGit(t, sourceCheckout, "commit", "-m", "chore: initial commit")
	runTestGit(t, sourceCheckout, "push", "-u", "origin", "main")
	sourceHeadBefore := runTestGit(t, sourceCheckout, "rev-parse", "HEAD")

	// Fake agy CLI implementing stream-json framing:
	// - Run 1: writes "still-broken" (causes verify failure)
	// - Run 2 (retry): sees verify error on stdin and writes "fixed"
	fakeAgy := filepath.Join(binDir, "agy")
	script := `#!/bin/sh
set -eu
input="$(cat)"
case "$input" in
  *'"event":"user"'*) ;;
  *) echo '{"event":"result","result":{"status":"ERROR","error":"bad stdin framing"}}'; exit 1 ;;
esac
count=0
if [ -f "` + attemptFile + `" ]; then
  count=$(cat "` + attemptFile + `")
fi
count=$((count + 1))
echo "$count" > "` + attemptFile + `"
if [ "$count" -eq 1 ]; then
  printf "still-broken\n" > app.txt
  echo '{"event":"step","text":"first try"}'
  echo '{"event":"result","result":{"status":"SUCCESS","response":"applied first attempt"}}'
else
  case "$input" in
    *"Verification Failed (Retry)"*)
      printf "fixed\n" > app.txt
      echo '{"event":"result","result":{"status":"SUCCESS","response":"fixed after verify error"}}'
      ;;
    *)
      echo '{"event":"result","result":{"status":"ERROR","error":"missing retry context"}}'
      exit 1
      ;;
  esac
fi
`
	if err := os.WriteFile(fakeAgy, []byte(script), 0o755); err != nil {
		t.Fatalf("write fake agy: %v", err)
	}

	agent, err := NewAgent(config.AgentConfig{
		Kind:           "agy",
		Bin:            fakeAgy,
		TimeoutSeconds: 30,
	})
	if err != nil {
		t.Fatalf("NewAgent: %v", err)
	}

	runner := &Runner{
		DataDir:       dataDir,
		Agent:         agent,
		GitHubEnabled: false,
	}

	capture := &store.Capture{
		ID:         "20261221-170000-deadbeef",
		Transcript: "Fix app.txt so it says fixed",
		Metadata: store.Metadata{
			VisibleText: []string{"broken", "broken"},
		},
	}
	project := config.ProjectConfig{
		ID:            "demo",
		RepoPath:      sourceCheckout,
		DefaultBranch: "main",
		VerifyCmd:     `grep -qx "fixed" app.txt`,
	}
	ticket := store.Ticket{
		ProjectID: "demo",
		Title:     "Fix app status text\nwith extra line.",
		Scope:     "ui",
	}
	logPath := filepath.Join(dataDir, "captures", capture.ID, "worker.log")

	res, err := runner.ExecuteFix(context.Background(), capture, project, ticket, tracker.IssueRef{}, "", logPath)
	if err != nil {
		t.Fatalf("ExecuteFix failed: %v\nlog:\n%s", err, res.AgentLog)
	}
	if !res.Verified {
		t.Fatalf("expected Verified=true")
	}
	if !res.Retried {
		t.Fatalf("expected Retried=true after first verify failure")
	}
	if res.CommitHash == "" {
		t.Fatalf("expected non-empty CommitHash")
	}
	if !strings.HasPrefix(res.Branch, "cue/"+capture.ID+"-") {
		t.Fatalf("unexpected branch name: %q", res.Branch)
	}

	// Source checkout must remain completely untouched.
	srcContent, err := os.ReadFile(filepath.Join(sourceCheckout, "app.txt"))
	if err != nil {
		t.Fatalf("read source app.txt: %v", err)
	}
	if string(srcContent) != initialContent {
		t.Fatalf("source checkout was modified! got %q", string(srcContent))
	}
	sourceHeadAfter := runTestGit(t, sourceCheckout, "rev-parse", "HEAD")
	if sourceHeadAfter != sourceHeadBefore {
		t.Fatalf("source checkout HEAD changed from %s to %s", sourceHeadBefore, sourceHeadAfter)
	}

	// Worktree should be cleaned up on success.
	if _, err := os.Stat(res.WorkDir); !os.IsNotExist(err) {
		t.Fatalf("expected worktree %s to be removed on success", res.WorkDir)
	}

	// Work log should exist and capture both runs.
	logBytes, err := os.ReadFile(logPath)
	if err != nil {
		t.Fatalf("read worker.log: %v", err)
	}
	logText := string(logBytes)
	if !strings.Contains(logText, "Agent Run 1") || !strings.Contains(logText, "Agent Run 2") {
		t.Fatalf("expected both runs in worker.log, got:\n%s", logText)
	}

	// Verify single-line Conventional Commit helper formatting.
	msg := CommitMessage(ticket.Scope, ticket.Title)
	if strings.ContainsAny(msg, "\r\n") {
		t.Fatalf("commit message must be single-line, got %q", msg)
	}
	if msg != "fix(ui): Fix app status text with extra line" {
		t.Fatalf("unexpected commit message: %q", msg)
	}
	if long := CommitMessage("feature", strings.Repeat("a", 100)); len(long) > 72 || !strings.HasPrefix(long, "feat(feature): ") {
		t.Fatalf("unexpected truncated commit message: %q (len=%d)", long, len(long))
	}
	if slug := Slugify("Move Skip Rest Button!! Below 3D View?"); slug != "move-skip-rest-button-below-3d-view" {
		t.Fatalf("unexpected slug: %q", slug)
	}
}
