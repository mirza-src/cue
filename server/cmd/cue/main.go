package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"mime/multipart"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"github.com/mirza-src/cue/server/internal/api"
	"github.com/mirza-src/cue/server/internal/config"
	"github.com/mirza-src/cue/server/internal/pipeline"
	"github.com/mirza-src/cue/server/internal/store"
	"github.com/mirza-src/cue/server/internal/tracker"
	"github.com/mirza-src/cue/server/internal/transcribe"
	"github.com/mirza-src/cue/server/internal/triage"
	"github.com/mirza-src/cue/server/internal/worker"
)

// Version is overridden at build time via -ldflags.
var Version = "dev"

func main() {
	if len(os.Args) < 2 {
		printUsage(os.Stderr)
		os.Exit(2)
	}

	var err error
	switch os.Args[1] {
	case "serve":
		err = cmdServe(os.Args[2:])
	case "status":
		err = cmdStatus(os.Args[2:])
	case "list":
		err = cmdList(os.Args[2:])
	case "inspect":
		err = cmdInspect(os.Args[2:])
	case "retry":
		err = cmdRetry(os.Args[2:])
	case "projects":
		err = cmdProjects(os.Args[2:])
	case "ingest":
		err = cmdIngest(os.Args[2:])
	case "--version", "-v", "version":
		fmt.Println(Version)
	case "--help", "-h", "help":
		printUsage(os.Stdout)
	default:
		fmt.Fprintf(os.Stderr, "unknown command: %s\n\n", os.Args[1])
		printUsage(os.Stderr)
		os.Exit(2)
	}

	if err != nil {
		fmt.Fprintf(os.Stderr, "cue: %v\n", err)
		os.Exit(1)
	}
}

func printUsage(w io.Writer) {
	fmt.Fprintf(w, `cue %s — voice + screenshot feedback capture server and CLI

Usage:
  cue <command> [flags]

Commands:
  serve [--config path]
      Start the HTTP server and async capture pipeline.
  status [--config path]
      Check server health endpoint.
  list [--config path] [--limit N]
      List recent captures newest-first.
  inspect [--config path] <id>
      Show full JSON details for a capture.
  retry [--config path] <id>
      Re-enqueue a failed or stalled capture.
  projects [--config path]
      List configured projects.
  ingest --audio <file> [--screenshot <file>] [--server <url>] [--token <tok>] [--meta <json>]
      Upload a capture to a running cue server.
  --version
      Print version and exit.
  --help
      Show this help message.
`, Version)
}

func cmdServe(args []string) error {
	fs := flag.NewFlagSet("serve", flag.ContinueOnError)
	cfgPath := fs.String("config", "", "path to JSON config file")
	if err := fs.Parse(args); err != nil {
		return err
	}

	cfg, err := config.Load(*cfgPath)
	if err != nil {
		return err
	}
	logger := slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: slog.LevelInfo}))

	st, err := store.Open(cfg.DataDir)
	if err != nil {
		return fmt.Errorf("open store: %w", err)
	}

	tr := transcribe.New(cfg.Transcribe)
	tri := triage.NewLLM(cfg.LLM)
	tk := tracker.NewGH(cfg.GitHub.GHBin)

	agent, err := worker.NewAgent(cfg.Agent)
	if err != nil {
		return fmt.Errorf("configure agent: %w", err)
	}
	runner := &worker.Runner{
		DataDir:       st.DataDir(),
		Agent:         agent,
		Tracker:       tk,
		GitHubEnabled: cfg.GitHub.Enabled,
		PublicBaseURL: cfg.PublicBaseURL,
	}

	pipe := pipeline.New(cfg, st, tr, tri, tk, runner, logger)

	apiSrv := &api.Server{
		Store:    st,
		Enqueuer: pipe,
		Projects: cfg.Projects,
		Token:    cfg.EffectiveToken(),
		Version:  Version,
	}

	httpSrv := &http.Server{
		Addr:              cfg.Listen,
		Handler:           apiSrv.Handler(),
		ReadHeaderTimeout: 10 * time.Second,
	}

	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	pipe.Start(ctx)

	errCh := make(chan error, 1)
	go func() {
		logger.Info("cue server listening", "addr", cfg.Listen, "data_dir", st.DataDir(), "version", Version)
		if err := httpSrv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			errCh <- err
		}
		close(errCh)
	}()

	select {
	case err := <-errCh:
		stop()
		pipe.Wait()
		return err
	case <-ctx.Done():
		logger.Info("shutting down cue server")
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		_ = httpSrv.Shutdown(shutdownCtx)
		pipe.Wait()
		return nil
	}
}

func cmdStatus(args []string) error {
	fs := flag.NewFlagSet("status", flag.ContinueOnError)
	cfgPath := fs.String("config", "", "path to JSON config file")
	if err := fs.Parse(args); err != nil {
		return err
	}
	cfg, err := config.Load(*cfgPath)
	if err != nil {
		return err
	}
	url := serverURLFromListen(cfg.Listen) + "/health"
	client := &http.Client{Timeout: 5 * time.Second}
	resp, err := client.Get(url)
	if err != nil {
		return fmt.Errorf("health check %s: %w", url, err)
	}
	defer func() { _ = resp.Body.Close() }()
	body, _ := io.ReadAll(resp.Body)
	fmt.Println(strings.TrimSpace(string(body)))
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("server returned HTTP %d", resp.StatusCode)
	}
	return nil
}

func cmdList(args []string) error {
	fs := flag.NewFlagSet("list", flag.ContinueOnError)
	cfgPath := fs.String("config", "", "path to JSON config file")
	limit := fs.Int("limit", store.DefaultListLimit, "max captures to list")
	if err := fs.Parse(args); err != nil {
		return err
	}
	cfg, err := config.Load(*cfgPath)
	if err != nil {
		return err
	}
	st, err := store.Open(cfg.DataDir)
	if err != nil {
		return err
	}
	items := st.List(*limit)
	enc := json.NewEncoder(os.Stdout)
	enc.SetIndent("", "  ")
	return enc.Encode(map[string]any{"captures": items})
}

func cmdInspect(args []string) error {
	fs := flag.NewFlagSet("inspect", flag.ContinueOnError)
	cfgPath := fs.String("config", "", "path to JSON config file")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if fs.NArg() != 1 {
		return fmt.Errorf("usage: cue inspect [--config path] <id>")
	}
	id := fs.Arg(0)
	cfg, err := config.Load(*cfgPath)
	if err != nil {
		return err
	}
	st, err := store.Open(cfg.DataDir)
	if err != nil {
		return err
	}
	c, ok := st.Get(id)
	if !ok {
		return fmt.Errorf("capture %q not found", id)
	}
	enc := json.NewEncoder(os.Stdout)
	enc.SetIndent("", "  ")
	return enc.Encode(c)
}

func cmdRetry(args []string) error {
	fs := flag.NewFlagSet("retry", flag.ContinueOnError)
	cfgPath := fs.String("config", "", "path to JSON config file")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if fs.NArg() != 1 {
		return fmt.Errorf("usage: cue retry [--config path] <id>")
	}
	id := fs.Arg(0)
	cfg, err := config.Load(*cfgPath)
	if err != nil {
		return err
	}

	// Prefer the running server endpoint so the capture is immediately re-enqueued.
	url := serverURLFromListen(cfg.Listen) + "/api/v1/captures/" + id + "/retry"
	req, err := http.NewRequest(http.MethodPost, url, nil)
	if err == nil {
		if tok := cfg.EffectiveToken(); tok != "" {
			req.Header.Set("Authorization", "Bearer "+tok)
		}
		client := &http.Client{Timeout: 5 * time.Second}
		if resp, rErr := client.Do(req); rErr == nil {
			defer func() { _ = resp.Body.Close() }()
			body, _ := io.ReadAll(resp.Body)
			fmt.Println(strings.TrimSpace(string(body)))
			if resp.StatusCode >= 200 && resp.StatusCode < 300 {
				return nil
			}
			return fmt.Errorf("retry returned HTTP %d", resp.StatusCode)
		}
	}

	st, err := store.Open(cfg.DataDir)
	if err != nil {
		return err
	}
	updated, err := st.Update(id, func(c *store.Capture) {
		c.Status = store.StatusQueued
		c.Error = ""
	})
	if err != nil {
		return err
	}
	enc := json.NewEncoder(os.Stdout)
	enc.SetIndent("", "  ")
	return enc.Encode(map[string]string{
		"id":         updated.ID,
		"status":     updated.Status,
		"updated_at": updated.UpdatedAt,
	})
}

func cmdProjects(args []string) error {
	fs := flag.NewFlagSet("projects", flag.ContinueOnError)
	cfgPath := fs.String("config", "", "path to JSON config file")
	if err := fs.Parse(args); err != nil {
		return err
	}
	cfg, err := config.Load(*cfgPath)
	if err != nil {
		return err
	}
	enc := json.NewEncoder(os.Stdout)
	enc.SetIndent("", "  ")
	return enc.Encode(map[string]any{"projects": cfg.Projects})
}

func cmdIngest(args []string) error {
	fs := flag.NewFlagSet("ingest", flag.ContinueOnError)
	audioPath := fs.String("audio", "", "path to audio file (required)")
	screenshotPath := fs.String("screenshot", "", "path to optional screenshot file")
	serverURL := fs.String("server", "http://"+config.DefaultListen, "cue server base URL")
	token := fs.String("token", "", "bearer token")
	meta := fs.String("meta", "", "optional metadata JSON string")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if strings.TrimSpace(*audioPath) == "" {
		return fmt.Errorf("--audio is required")
	}

	var buf bytes.Buffer
	mw := multipart.NewWriter(&buf)

	if err := addFilePart(mw, "audio", *audioPath); err != nil {
		return err
	}
	if strings.TrimSpace(*screenshotPath) != "" {
		if err := addFilePart(mw, "screenshot", *screenshotPath); err != nil {
			return err
		}
	}
	if strings.TrimSpace(*meta) != "" {
		if err := mw.WriteField("metadata", *meta); err != nil {
			return err
		}
	}
	if err := mw.Close(); err != nil {
		return err
	}

	endpoint := strings.TrimRight(*serverURL, "/") + "/api/v1/ingest"
	req, err := http.NewRequest(http.MethodPost, endpoint, &buf)
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", mw.FormDataContentType())
	if tok := strings.TrimSpace(*token); tok != "" {
		req.Header.Set("Authorization", "Bearer "+tok)
	}

	client := &http.Client{Timeout: 60 * time.Second}
	resp, err := client.Do(req)
	if err != nil {
		return fmt.Errorf("ingest request: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()
	body, _ := io.ReadAll(resp.Body)
	fmt.Println(strings.TrimSpace(string(body)))
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return fmt.Errorf("ingest returned HTTP %d", resp.StatusCode)
	}
	return nil
}

func addFilePart(mw *multipart.Writer, field, path string) error {
	f, err := os.Open(path)
	if err != nil {
		return fmt.Errorf("open %s %q: %w", field, path, err)
	}
	defer func() { _ = f.Close() }()
	part, err := mw.CreateFormFile(field, filepath.Base(path))
	if err != nil {
		return err
	}
	_, err = io.Copy(part, f)
	return err
}

func serverURLFromListen(listen string) string {
	addr := strings.TrimSpace(listen)
	if strings.HasPrefix(addr, ":") {
		addr = "127.0.0.1" + addr
	} else if strings.HasPrefix(addr, "0.0.0.0:") {
		addr = "127.0.0.1:" + strings.TrimPrefix(addr, "0.0.0.0:")
	}
	return "http://" + addr
}
