package store

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestStoreCRUDOrderingAndReload(t *testing.T) {
	dir := t.TempDir()
	st, err := Open(dir)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}

	c1, err := st.Create(Metadata{
		Device:      "phone",
		TriggerMode: "assist",
		PackageName: "dev.example.one",
		VisibleText: []string{"Hello", "World"},
	})
	if err != nil {
		t.Fatalf("Create c1: %v", err)
	}
	if c1.Status != StatusQueued {
		t.Fatalf("expected queued status, got %q", c1.Status)
	}
	if len(c1.ID) < 16 || !strings.Contains(c1.ID, "-") {
		t.Fatalf("unexpected capture ID format: %q", c1.ID)
	}

	// Ensure deterministic timestamp separation for ordering.
	time.Sleep(10 * time.Millisecond)
	c2, err := st.Create(Metadata{
		Device:      "desktop",
		TriggerMode: "desktop",
		WindowTitle: "Browser",
	})
	if err != nil {
		t.Fatalf("Create c2: %v", err)
	}

	_, err = st.Update(c1.ID, func(c *Capture) {
		c.Status = StatusPROpened
		c.Transcript = "Move button down"
		c.Ticket = &Ticket{
			ProjectID:  "demo",
			Confidence: 0.92,
			Title:      "Move button",
		}
		c.IssueURL = "https://github.com/org/repo/issues/1"
		c.PRURL = "https://github.com/org/repo/pull/2"
	})
	if err != nil {
		t.Fatalf("Update c1: %v", err)
	}

	// Verify atomic reload from disk.
	reloaded, err := Open(dir)
	if err != nil {
		t.Fatalf("Reload Open: %v", err)
	}
	got, ok := reloaded.Get(c1.ID)
	if !ok {
		t.Fatalf("missing c1 after reload")
	}
	if got.Status != StatusPROpened || got.Transcript != "Move button down" {
		t.Fatalf("unexpected reloaded capture: %+v", got)
	}
	if got.Ticket == nil || got.Ticket.ProjectID != "demo" || got.Ticket.Title != "Move button" {
		t.Fatalf("unexpected reloaded ticket: %+v", got.Ticket)
	}

	// Verify newest-first ordering.
	list := reloaded.List(0)
	if len(list) != 2 {
		t.Fatalf("expected 2 summaries, got %d", len(list))
	}
	if list[0].ID != c2.ID && list[1].ID != c2.ID {
		t.Fatalf("missing c2 in list: %+v", list)
	}
	if list[0].CreatedAt < list[1].CreatedAt {
		t.Fatalf("expected newest-first ordering, got %s before %s", list[0].CreatedAt, list[1].CreatedAt)
	}

	// Verify limit enforcement.
	limited := reloaded.List(1)
	if len(limited) != 1 {
		t.Fatalf("expected 1 summary with limit=1, got %d", len(limited))
	}

	// Verify mutation of returned copy does not affect store.
	got.Transcript = "mutated"
	fresh, _ := reloaded.Get(c1.ID)
	if fresh.Transcript != "Move button down" {
		t.Fatalf("Get did not return isolated copy")
	}
}

func TestStoreAssetsAndPathTraversal(t *testing.T) {
	dir := t.TempDir()
	st, err := Open(dir)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	c, err := st.Create(Metadata{})
	if err != nil {
		t.Fatalf("Create: %v", err)
	}

	saved, err := st.SaveAsset(c.ID, "screen.webp", bytes.NewReader([]byte("webp-data")))
	if err != nil {
		t.Fatalf("SaveAsset: %v", err)
	}
	if filepath.Dir(saved) != filepath.Join(st.DataDir(), "captures", c.ID) {
		t.Fatalf("unexpected asset dir: %s", saved)
	}

	gotPath, err := st.AssetPath(c.ID, "screen.webp")
	if err != nil {
		t.Fatalf("AssetPath: %v", err)
	}
	raw, err := os.ReadFile(gotPath)
	if err != nil {
		t.Fatalf("ReadFile: %v", err)
	}
	if string(raw) != "webp-data" {
		t.Fatalf("unexpected asset contents: %q", string(raw))
	}

	if err := st.WriteLog(c.ID, "worker.log", []byte("ok\n")); err != nil {
		t.Fatalf("WriteLog: %v", err)
	}
	logPath, err := st.AssetPath(c.ID, "worker.log")
	if err != nil {
		t.Fatalf("AssetPath worker.log: %v", err)
	}
	if _, err := os.Stat(logPath); err != nil {
		t.Fatalf("expected worker.log: %v", err)
	}

	// Missing valid asset returns ErrNotFound.
	if _, err := st.AssetPath(c.ID, "missing.webp"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("expected ErrNotFound, got %v", err)
	}

	// Traversal attempts must all be rejected with ErrInvalidPath.
	badIDs := []string{"", ".", "..", "../etc", "a/b", "a\\b", "foo..bar"}
	for _, id := range badIDs {
		if _, err := st.CaptureDir(id); !errors.Is(err, ErrInvalidPath) {
			t.Errorf("CaptureDir(%q) expected ErrInvalidPath, got %v", id, err)
		}
		if _, err := st.AssetPath(id, "screen.webp"); !errors.Is(err, ErrInvalidPath) {
			t.Errorf("AssetPath(%q, screen.webp) expected ErrInvalidPath, got %v", id, err)
		}
	}

	badNames := []string{"", ".", "..", "../state.json", "sub/file.webp", "sub\\file.webp", "a..b.webp", "a\x00b"}
	for _, name := range badNames {
		if _, err := st.SaveAsset(c.ID, name, bytes.NewReader([]byte("x"))); !errors.Is(err, ErrInvalidPath) {
			t.Errorf("SaveAsset(%q) expected ErrInvalidPath, got %v", name, err)
		}
		if _, err := st.AssetPath(c.ID, name); !errors.Is(err, ErrInvalidPath) {
			t.Errorf("AssetPath(%q) expected ErrInvalidPath, got %v", name, err)
		}
		if err := st.WriteLog(c.ID, name, []byte("x")); !errors.Is(err, ErrInvalidPath) {
			t.Errorf("WriteLog(%q) expected ErrInvalidPath, got %v", name, err)
		}
	}
}
