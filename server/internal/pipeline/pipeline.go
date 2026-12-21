package pipeline

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/mirza-src/cue/server/internal/config"
	"github.com/mirza-src/cue/server/internal/store"
	"github.com/mirza-src/cue/server/internal/tracker"
	"github.com/mirza-src/cue/server/internal/transcribe"
	"github.com/mirza-src/cue/server/internal/triage"
	"github.com/mirza-src/cue/server/internal/worker"
)

// Pipeline processes queued captures through transcription, triage, issue creation,
// isolated agent fixing, and notifications with bounded concurrency.
type Pipeline struct {
	Cfg         *config.Config
	Store       *store.Store
	Transcriber transcribe.Transcriber
	Triager     triage.Triager
	Tracker     tracker.IssueTracker
	Runner      *worker.Runner
	Logger      *slog.Logger
	HTTPClient  *http.Client

	mu       sync.Mutex
	cond     *sync.Cond
	queue    []string
	queued   map[string]bool
	inFlight map[string]bool
	rerun    map[string]bool
	closed   bool
	wg       sync.WaitGroup
}

// New constructs a Pipeline with sensible defaults.
func New(
	cfg *config.Config,
	st *store.Store,
	tr transcribe.Transcriber,
	tri triage.Triager,
	tk tracker.IssueTracker,
	runner *worker.Runner,
	logger *slog.Logger,
) *Pipeline {
	if logger == nil {
		logger = slog.Default()
	}
	p := &Pipeline{
		Cfg:         cfg,
		Store:       st,
		Transcriber: tr,
		Triager:     tri,
		Tracker:     tk,
		Runner:      runner,
		Logger:      logger,
		HTTPClient:  &http.Client{Timeout: 10 * time.Second},
		queued:      make(map[string]bool),
		inFlight:    make(map[string]bool),
		rerun:       make(map[string]bool),
	}
	p.cond = sync.NewCond(&p.mu)
	return p
}

// Start launches the worker pool and re-enqueues any captures left in queued state.
func (p *Pipeline) Start(ctx context.Context) {
	workers := 1
	if p.Cfg != nil && p.Cfg.Agent.MaxConcurrency > 0 {
		workers = p.Cfg.Agent.MaxConcurrency
	}

	p.mu.Lock()
	p.closed = false
	p.mu.Unlock()

	for _, id := range p.Store.ListByStatus(store.StatusQueued) {
		p.Enqueue(id)
	}

	go func() {
		<-ctx.Done()
		p.mu.Lock()
		p.closed = true
		p.cond.Broadcast()
		p.mu.Unlock()
	}()

	for i := 0; i < workers; i++ {
		p.wg.Add(1)
		go p.workerLoop(ctx)
	}
}

// Wait blocks until all worker goroutines have exited.
func (p *Pipeline) Wait() {
	p.wg.Wait()
}

// Enqueue schedules a capture ID for asynchronous processing without blocking or dropping.
func (p *Pipeline) Enqueue(id string) {
	id = strings.TrimSpace(id)
	if id == "" {
		return
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.closed {
		return
	}
	if p.inFlight[id] {
		p.rerun[id] = true
		return
	}
	if p.queued[id] {
		return
	}
	p.queue = append(p.queue, id)
	p.queued[id] = true
	p.cond.Signal()
}

func (p *Pipeline) nextJob() (string, bool) {
	p.mu.Lock()
	defer p.mu.Unlock()
	for len(p.queue) == 0 && !p.closed {
		p.cond.Wait()
	}
	if len(p.queue) == 0 && p.closed {
		return "", false
	}
	id := p.queue[0]
	p.queue = p.queue[1:]
	delete(p.queued, id)
	p.inFlight[id] = true
	return id, true
}

func (p *Pipeline) finishJob(id string) {
	p.mu.Lock()
	defer p.mu.Unlock()
	delete(p.inFlight, id)
	if p.rerun[id] {
		delete(p.rerun, id)
		if !p.closed && !p.queued[id] {
			p.queue = append(p.queue, id)
			p.queued[id] = true
			p.cond.Signal()
		}
	}
}

func (p *Pipeline) workerLoop(ctx context.Context) {
	defer p.wg.Done()
	for {
		id, ok := p.nextJob()
		if !ok {
			return
		}
		if ctx.Err() != nil {
			p.finishJob(id)
			return
		}
		p.Process(ctx, id)
		p.finishJob(id)
	}
}

// Process runs a single capture through transcription, triage, issue creation,
// optional isolated worker fix, and notifications.
func (p *Pipeline) Process(ctx context.Context, id string) {
	capState, ok := p.Store.Get(id)
	if !ok {
		p.Logger.Warn("pipeline capture missing", "id", id)
		return
	}

	// Step 1: Transcription (initial audio and/or pending follow-up audio).
	needMainAudio := strings.TrimSpace(capState.Transcript) == "" && capState.HasAudio
	needFollowUps := len(capState.PendingAudioFiles) > 0
	if needMainAudio || needFollowUps {
		if p.Transcriber == nil {
			p.fail(ctx, id, fmt.Errorf("transcriber is not configured"))
			return
		}
		var err error
		capState, err = p.Store.Update(id, func(c *store.Capture) {
			c.Status = store.StatusTranscribing
			c.Error = ""
		})
		if err != nil {
			p.Logger.Error("update transcribing state", "id", id, "err", err)
			return
		}

		if needMainAudio {
			audioName := strings.TrimSpace(capState.AudioFilename)
			if audioName == "" {
				audioName = "audio.ogg"
			}
			audioPath, err := p.Store.AssetPath(id, audioName)
			if err != nil {
				p.fail(ctx, id, fmt.Errorf("locate audio %q: %w", audioName, err))
				return
			}
			text, err := p.Transcriber.Transcribe(ctx, audioPath)
			if err != nil {
				p.fail(ctx, id, fmt.Errorf("transcribe audio: %w", err))
				return
			}
			capState, err = p.Store.Update(id, func(c *store.Capture) {
				c.Transcript = text
			})
			if err != nil {
				p.Logger.Error("save transcript", "id", id, "err", err)
				return
			}
		}

		if needFollowUps {
			pending := append([]string(nil), capState.PendingAudioFiles...)
			for _, name := range pending {
				audioPath, err := p.Store.AssetPath(id, name)
				if err != nil {
					p.fail(ctx, id, fmt.Errorf("locate follow-up audio %q: %w", name, err))
					return
				}
				text, err := p.Transcriber.Transcribe(ctx, audioPath)
				if err != nil {
					p.fail(ctx, id, fmt.Errorf("transcribe follow-up audio: %w", err))
					return
				}
				now := time.Now().UTC().Format(time.RFC3339)
				capState, err = p.Store.Update(id, func(c *store.Capture) {
					c.FollowUps = append(c.FollowUps, store.FollowUp{
						Text:      text,
						CreatedAt: now,
					})
					c.PendingAudioFiles = removeString(c.PendingAudioFiles, name)
				})
				if err != nil {
					p.Logger.Error("save follow-up transcript", "id", id, "err", err)
					return
				}
			}
		}
	}

	// Step 2: Triage.
	if p.Triager == nil {
		p.fail(ctx, id, fmt.Errorf("triager is not configured"))
		return
	}
	var err error
	capState, err = p.Store.Update(id, func(c *store.Capture) {
		c.Status = store.StatusTriaging
		c.Error = ""
	})
	if err != nil {
		p.Logger.Error("update triaging state", "id", id, "err", err)
		return
	}

	screenshotPath := ""
	if capState.HasScreenshot {
		name := strings.TrimSpace(capState.ScreenshotFilename)
		if name == "" {
			name = "screen.webp"
		}
		if resolved, sErr := p.Store.AssetPath(id, name); sErr == nil {
			screenshotPath = resolved
		}
	}

	ticket, err := p.Triager.Triage(ctx, triage.Input{
		Metadata:       capState.Metadata,
		Transcript:     capState.Transcript,
		FollowUps:      capState.FollowUps,
		ScreenshotPath: screenshotPath,
		Projects:       p.Cfg.Projects,
	})
	if err != nil {
		p.fail(ctx, id, fmt.Errorf("triage: %w", err))
		return
	}

	capState, err = p.Store.Update(id, func(c *store.Capture) {
		t := ticket
		c.Ticket = &t
		if ticket.NeedsClarification {
			c.Status = store.StatusNeedsClarification
			c.ClarificationQuestion = ticket.ClarificationQuestion
		} else {
			c.ClarificationQuestion = ""
		}
	})
	if err != nil {
		p.Logger.Error("save ticket", "id", id, "err", err)
		return
	}

	if ticket.NeedsClarification {
		p.Notify(ctx, store.StatusNeedsClarification, capState)
		return
	}

	// Step 3: Resolve project.
	project, found := p.Cfg.FindProject(ticket.ProjectID)
	if !found {
		if matched, _ := triage.MatchProjectDeterministic(capState.Metadata, p.Cfg.Projects); matched != nil {
			project = *matched
			found = true
		}
	}
	if !found {
		question := "Which project does this feedback belong to?"
		capState, err = p.Store.Update(id, func(c *store.Capture) {
			c.Status = store.StatusNeedsClarification
			c.ClarificationQuestion = question
			if c.Ticket != nil {
				c.Ticket.NeedsClarification = true
				c.Ticket.ClarificationQuestion = question
			}
		})
		if err != nil {
			p.Logger.Error("save project clarification", "id", id, "err", err)
			return
		}
		p.Notify(ctx, store.StatusNeedsClarification, capState)
		return
	}

	// Step 4: Create GitHub issue if enabled.
	issue := tracker.IssueRef{Number: capState.IssueNumber, URL: capState.IssueURL}
	if p.Cfg.GitHub.Enabled && p.Tracker != nil && strings.TrimSpace(project.GitHubRepo) != "" && capState.IssueURL == "" {
		body := tracker.FormatIssueBody(capState, project, ticket, p.Cfg.PublicBaseURL)
		created, err := p.Tracker.CreateIssue(ctx, project.GitHubRepo, ticket.Title, body, p.Cfg.GitHub.Labels)
		if err != nil {
			p.fail(ctx, id, fmt.Errorf("create issue: %w", err))
			return
		}
		issue = created
		capState, err = p.Store.Update(id, func(c *store.Capture) {
			c.IssueURL = created.URL
			c.IssueNumber = created.Number
			c.Status = store.StatusTicketCreated
		})
		if err != nil {
			p.Logger.Error("save issue ref", "id", id, "err", err)
			return
		}
		p.Notify(ctx, store.StatusTicketCreated, capState)
	}

	// Step 5: Autonomy decision.
	autonomy := strings.ToLower(strings.TrimSpace(project.Autonomy))
	if autonomy == "" {
		autonomy = config.DefaultAutonomy
	}
	switch autonomy {
	case "issue-only":
		capState, err = p.Store.Update(id, func(c *store.Capture) {
			c.Status = store.StatusDone
		})
		if err == nil {
			p.Notify(ctx, store.StatusDone, capState)
		}
		return
	case "triage":
		shouldRun := ticket.Confidence >= 0.75 && !ticket.NeedsClarification && !strings.EqualFold(strings.TrimSpace(ticket.Scope), "large")
		if !shouldRun {
			capState, err = p.Store.Update(id, func(c *store.Capture) {
				c.Status = store.StatusTicketCreated
			})
			if err == nil {
				p.Notify(ctx, store.StatusTicketCreated, capState)
			}
			return
		}
	case "auto-pr":
		// Always run worker.
	default:
		capState, err = p.Store.Update(id, func(c *store.Capture) {
			c.Status = store.StatusTicketCreated
		})
		if err == nil {
			p.Notify(ctx, store.StatusTicketCreated, capState)
		}
		return
	}

	// Step 6: Run isolated coding agent worker.
	if p.Runner == nil {
		p.fail(ctx, id, fmt.Errorf("worker runner is not configured"))
		return
	}
	capState, err = p.Store.Update(id, func(c *store.Capture) {
		c.Status = store.StatusWorking
	})
	if err != nil {
		p.Logger.Error("update working state", "id", id, "err", err)
		return
	}
	p.Notify(ctx, store.StatusWorking, capState)

	workLogPath := ""
	if dir, dErr := p.Store.CaptureDir(id); dErr == nil {
		workLogPath = filepath.Join(dir, "worker.log")
	}

	res, err := p.Runner.ExecuteFix(ctx, capState, project, ticket, issue, screenshotPath, workLogPath)
	if err != nil {
		if res.Branch != "" {
			_, _ = p.Store.Update(id, func(c *store.Capture) {
				c.Branch = res.Branch
			})
		}
		p.fail(ctx, id, fmt.Errorf("worker: %w", err))
		return
	}

	capState, err = p.Store.Update(id, func(c *store.Capture) {
		c.Branch = res.Branch
		if res.PRURL != "" {
			c.PRURL = res.PRURL
			c.Status = store.StatusPROpened
		} else {
			c.Status = store.StatusDone
		}
	})
	if err != nil {
		p.Logger.Error("save worker result", "id", id, "err", err)
		return
	}
	p.Notify(ctx, capState.Status, capState)
}

func (p *Pipeline) fail(ctx context.Context, id string, cause error) {
	p.Logger.Error("capture failed", "id", id, "err", cause)
	capState, err := p.Store.Update(id, func(c *store.Capture) {
		c.Status = store.StatusFailed
		c.Error = cause.Error()
	})
	if err != nil {
		p.Logger.Error("persist failed state", "id", id, "err", err)
		return
	}
	p.Notify(ctx, store.StatusFailed, capState)
}

// Notify delivers status updates via webhook and/or command. Errors are logged only.
func (p *Pipeline) Notify(ctx context.Context, event string, c *store.Capture) {
	if p.Cfg == nil || c == nil {
		return
	}
	title := ""
	if c.Ticket != nil {
		title = c.Ticket.Title
	}
	if webhook := strings.TrimSpace(p.Cfg.Notify.WebhookURL); webhook != "" {
		payload, err := json.Marshal(map[string]string{
			"event":      event,
			"capture_id": c.ID,
			"status":     c.Status,
			"title":      title,
			"issue_url":  c.IssueURL,
			"pr_url":     c.PRURL,
			"question":   c.ClarificationQuestion,
			"error":      c.Error,
		})
		if err == nil {
			reqCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
			req, rErr := http.NewRequestWithContext(reqCtx, http.MethodPost, webhook, bytes.NewReader(payload))
			if rErr == nil {
				req.Header.Set("Content-Type", "application/json")
				client := p.HTTPClient
				if client == nil {
					client = &http.Client{Timeout: 10 * time.Second}
				}
				resp, doErr := client.Do(req)
				if doErr != nil {
					p.Logger.Warn("notify webhook failed", "id", c.ID, "err", doErr)
				} else {
					_ = resp.Body.Close()
				}
			}
			cancel()
		}
	}

	if shellCmd := strings.TrimSpace(p.Cfg.Notify.Command); shellCmd != "" {
		cmdCtx, cancel := context.WithTimeout(ctx, 30*time.Second)
		defer cancel()
		cmd := exec.CommandContext(cmdCtx, "sh", "-c", shellCmd)
		cmd.Env = append(os.Environ(),
			"CUE_EVENT="+event,
			"CUE_CAPTURE_ID="+c.ID,
			"CUE_STATUS="+c.Status,
			"CUE_TITLE="+title,
			"CUE_ISSUE_URL="+c.IssueURL,
			"CUE_PR_URL="+c.PRURL,
			"CUE_QUESTION="+c.ClarificationQuestion,
			"CUE_ERROR="+c.Error,
		)
		if out, err := cmd.CombinedOutput(); err != nil {
			p.Logger.Warn("notify command failed", "id", c.ID, "err", err, "out", strings.TrimSpace(string(out)))
		}
	}
}

func removeString(items []string, target string) []string {
	out := make([]string, 0, len(items))
	for _, s := range items {
		if s != target {
			out = append(out, s)
		}
	}
	return out
}
