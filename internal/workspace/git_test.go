package workspace

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestValidateBranchAndGHRepo(t *testing.T) {
	badBranches := []string{"", "-b", "foo..bar", "a//b", "main/", "foo.lock", "main;id"}
	for _, b := range badBranches {
		if err := ValidateBranch(b); err == nil {
			t.Errorf("expected ValidateBranch(%q) to fail", b)
		}
	}
	for _, b := range []string{"main", "feat/git-integration", "release-1.0_rc1"} {
		if err := ValidateBranch(b); err != nil {
			t.Errorf("unexpected error for %q: %v", b, err)
		}
	}
	badRepos := []string{"", "noslash", "a/b/c", "../repo", "owner/repo;id"}
	for _, r := range badRepos {
		if err := ValidateGHRepo(r); err == nil {
			t.Errorf("expected ValidateGHRepo(%q) to fail", r)
		}
	}
	if err := ValidateGHRepo("octocat/hello-world"); err != nil {
		t.Errorf("unexpected error for valid repo: %v", err)
	}
}

func TestListBranchesAndPrepareWorktree(t *testing.T) {
	root := t.TempDir()
	mgr, err := NewManager(root)
	if err != nil {
		t.Fatal(err)
	}
	repo := filepath.Join(root, "demo")
	if err := os.MkdirAll(repo, 0o755); err != nil {
		t.Fatal(err)
	}
	runGit := func(args ...string) {
		t.Helper()
		cmd := exec.Command("git", args...)
		cmd.Dir = repo
		cmd.Env = append(os.Environ(),
			"GIT_AUTHOR_NAME=Test",
			"GIT_AUTHOR_EMAIL=test@example.com",
			"GIT_COMMITTER_NAME=Test",
			"GIT_COMMITTER_EMAIL=test@example.com",
		)
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v failed: %s (%v)", args, string(out), err)
		}
	}
	runGit("init", "-b", "main")
	if err := os.WriteFile(filepath.Join(repo, "README.md"), []byte("hi\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	runGit("add", "README.md")
	runGit("commit", "-m", "init")
	runGit("branch", "develop")

	ctx := context.Background()
	bl, err := mgr.ListBranches(ctx, repo)
	if err != nil {
		t.Fatal(err)
	}
	if !bl.IsGit || bl.Current != "main" || len(bl.Branches) < 2 {
		t.Fatalf("unexpected branch list: %+v", bl)
	}

	// Create new branch inside main repo.
	info, err := mgr.PrepareWorkspace(ctx, PrepareOptions{
		Cwd:       repo,
		Branch:    "develop",
		NewBranch: "feat/local",
	})
	if err != nil {
		t.Fatalf("PrepareWorkspace checkout+new branch failed: %v", err)
	}
	if info.Branch != "feat/local" {
		t.Fatalf("expected branch feat/local, got %q", info.Branch)
	}

	// Create isolated worktree from main with new branch.
	wt, err := mgr.PrepareWorkspace(ctx, PrepareOptions{
		Cwd:         repo,
		Branch:      "main",
		NewBranch:   "feat/parallel",
		UseWorktree: true,
	})
	if err != nil {
		t.Fatalf("PrepareWorkspace worktree failed: %v", err)
	}
	if !strings.Contains(wt.Path, ".worktrees") || wt.Branch != "feat/parallel" {
		t.Fatalf("unexpected worktree info: %+v", wt)
	}
	if _, err := os.Stat(filepath.Join(wt.Path, "README.md")); err != nil {
		t.Fatalf("expected README.md inside worktree: %v", err)
	}
}

func TestParseGHDeviceLineAndDeleteLocalWorkspace(t *testing.T) {
	code, url := parseGHDeviceLine("! First copy your one-time code: A1B2-C3D4")
	if code != "A1B2-C3D4" || url != "" {
		t.Fatalf("unexpected parse result: code=%q url=%q", code, url)
	}
	code, url = parseGHDeviceLine("Open this URL to continue in your web browser: https://github.com/login/device")
	if code != "" || url != "https://github.com/login/device" {
		t.Fatalf("unexpected url parse result: code=%q url=%q", code, url)
	}

	root := t.TempDir()
	mgr, err := NewManager(root)
	if err != nil {
		t.Fatal(err)
	}
	if err := mgr.DeleteLocalWorkspace(context.Background(), root); err == nil {
		t.Fatal("expected deleting workspace root to fail")
	}
	sub := filepath.Join(root, "clone-a")
	if err := os.MkdirAll(sub, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := mgr.DeleteLocalWorkspace(context.Background(), sub); err != nil {
		t.Fatalf("expected deleting subdir to succeed: %v", err)
	}
	if _, err := os.Stat(sub); !os.IsNotExist(err) {
		t.Fatalf("expected subdir removed, err=%v", err)
	}
}
