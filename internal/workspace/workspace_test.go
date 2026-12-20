package workspace

import (
	"context"
	"os"
	"path/filepath"
	"testing"
)

func TestResolveConfinementAndSearch(t *testing.T) {
	root := t.TempDir()
	mgr, err := NewManager(root)
	if err != nil {
		t.Fatal(err)
	}

	// Valid subdir
	proj := filepath.Join(root, "demo")
	if err := os.MkdirAll(filepath.Join(proj, "src"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(proj, "src", "main.go"), []byte("package main"), 0o644); err != nil {
		t.Fatal(err)
	}

	got, err := mgr.Resolve(proj)
	if err != nil || got == "" {
		t.Fatalf("expected valid resolve, got=%q err=%v", got, err)
	}

	// Traversal blocked
	if _, err := mgr.Resolve("../etc/passwd"); err == nil {
		t.Fatal("expected traversal to fail")
	}
	if _, err := mgr.Resolve("/etc/passwd"); err == nil {
		t.Fatal("expected absolute outside path to fail")
	}

	// Symlink escape blocked
	outside := t.TempDir()
	link := filepath.Join(root, "escape")
	if err := os.Symlink(outside, link); err == nil {
		if _, err := mgr.Resolve(link); err == nil {
			t.Fatal("expected symlink escape to fail")
		}
	}

	// SearchFiles
	files, err := mgr.SearchFiles(context.Background(), proj, "main", 10)
	if err != nil {
		t.Fatal(err)
	}
	if len(files) != 1 || files[0] != "src/main.go" {
		t.Fatalf("unexpected search result: %v", files)
	}
}
