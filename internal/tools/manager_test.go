package tools

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestValidationRejectsInjection(t *testing.T) {
	badTools := []string{"", "go;rm -rf /", "../bin/sh", "-v", "node$(id)", "go && ls"}
	for _, bt := range badTools {
		if err := ValidateTool(bt); err == nil {
			t.Errorf("expected ValidateTool(%q) to fail", bt)
		}
	}
	badVersions := []string{"1.0;id", "--help", "../2.0", "1.0 && echo"}
	for _, bv := range badVersions {
		if err := ValidateVersion(bv); err == nil {
			t.Errorf("expected ValidateVersion(%q) to fail", bv)
		}
	}
	if err := ValidateTool("java"); err != nil {
		t.Errorf("unexpected error for java: %v", err)
	}
	if err := ValidateTool("aqua:cli/cli"); err != nil {
		t.Errorf("unexpected error for aqua:cli/cli: %v", err)
	}
	if err := ValidateVersion("temurin-21"); err != nil {
		t.Errorf("unexpected error for temurin-21: %v", err)
	}
}

func TestFakeMiseManager(t *testing.T) {
	dir := t.TempDir()
	script := filepath.Join(dir, "mise")
	content := `#!/bin/sh
case "$1" in
  ls)
    echo '{"go":[{"version":"1.24.0","requested_version":"1.24","install_path":"/opt/tools/mise/go/1.24.0","installed":true,"active":true}]}'
    ;;
  outdated)
    echo '{"go":{"name":"go","requested":"1.24","current":"1.24.0","bump":"1.25.0","latest":"1.24.2"}}'
    ;;
  registry)
    echo "go core:go"
    echo "java core:java"
    echo "node core:node"
    ;;
  ls-remote)
    echo "1.24.0"
    echo "1.24.1"
    echo "1.24.2"
    ;;
  use)
    echo "installing $3"
    ;;
  unuse)
    echo "removing $3"
    ;;
  upgrade)
    echo "upgrading $@"
    ;;
  prune)
    echo "pruned old versions"
    ;;
  reshim)
    echo "reshimmed"
    ;;
  *)
    echo "unknown $@" >&2
    exit 1
    ;;
esac
`
	if err := os.WriteFile(script, []byte(content), 0o755); err != nil {
		t.Fatal(err)
	}

	mgr := NewManager(script)
	ctx := context.Background()

	list, err := mgr.List(ctx)
	if err != nil {
		t.Fatalf("List failed: %v", err)
	}
	if len(list) != 1 || list[0].Name != "go" || list[0].Version != "1.24.0" {
		t.Fatalf("unexpected list: %+v", list)
	}

	outdated, err := mgr.CheckOutdated(ctx, true)
	if err != nil {
		t.Fatalf("CheckOutdated failed: %v", err)
	}
	if len(outdated) != 1 || outdated[0].Latest != "1.24.2" || outdated[0].Bump != "1.25.0" {
		t.Fatalf("unexpected outdated: %+v", outdated)
	}

	reg, err := mgr.SearchRegistry(ctx, "jav", 10)
	if err != nil {
		t.Fatalf("SearchRegistry failed: %v", err)
	}
	if len(reg) != 1 || reg[0].Name != "java" {
		t.Fatalf("unexpected registry search: %+v", reg)
	}

	vers, err := mgr.ListRemoteVersions(ctx, "go", 2)
	if err != nil {
		t.Fatalf("ListRemoteVersions failed: %v", err)
	}
	if len(vers) != 2 || vers[0] != "1.24.2" || vers[1] != "1.24.1" {
		t.Fatalf("unexpected remote versions: %v", vers)
	}

	doneCh := make(chan Job, 4)
	mgr.OnJobUpdate = func(j Job) {
		if j.Status == "succeeded" || j.Status == "failed" {
			doneCh <- j
		}
	}

	job, err := mgr.StartInstall("go", "1.24.2")
	if err != nil {
		t.Fatalf("StartInstall failed: %v", err)
	}
	select {
	case finished := <-doneCh:
		if finished.ID != job.ID || finished.Status != "succeeded" {
			t.Fatalf("unexpected finished job: %+v", finished)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for install job")
	}
}

func TestRestoreMissing(t *testing.T) {
	dir := t.TempDir()
	// 1. All installed -> no-op
	allOK := filepath.Join(dir, "mise-ok")
	if err := os.WriteFile(allOK, []byte("#!/bin/sh\necho '{\"go\":[{\"version\":\"1.24.0\",\"installed\":true,\"active\":true}]}'\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	if _, started, err := NewManager(allOK).RestoreMissing(context.Background()); err != nil || started {
		t.Fatalf("expected no restore job, started=%v err=%v", started, err)
	}

	// 2. Missing tool -> launches async restore job
	missing := filepath.Join(dir, "mise-missing")
	if err := os.WriteFile(missing, []byte(`#!/bin/sh
case "$1" in
  ls) echo '{"go":[{"version":"1.24.0","installed":false,"active":false}]}' ;;
  install) echo "installed missing" ;;
  reshim) echo "reshimmed" ;;
esac
`), 0o755); err != nil {
		t.Fatal(err)
	}
	mgr := NewManager(missing)
	doneCh := make(chan Job, 2)
	mgr.OnJobUpdate = func(j Job) {
		if j.Status == "succeeded" || j.Status == "failed" {
			doneCh <- j
		}
	}
	job, started, err := mgr.RestoreMissing(context.Background())
	if err != nil || !started {
		t.Fatalf("expected restore job to start, started=%v err=%v", started, err)
	}
	select {
	case finished := <-doneCh:
		if finished.ID != job.ID || finished.Action != "restore" || finished.Status != "succeeded" {
			t.Fatalf("unexpected finished restore job: %+v", finished)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for restore job")
	}
}
