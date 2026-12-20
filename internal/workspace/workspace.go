package workspace

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"
)

var (
	ErrInvalidPath = errors.New("path escapes workspace root")
	validNameRe    = regexp.MustCompile(`^[a-zA-Z0-9._-]+$`)
)

const maxDiffBytes = 256 * 1024

// Info describes a workspace folder under WORKSPACES_DIR.
type Info struct {
	Name       string `json:"name"`
	Path       string `json:"path"`
	IsGit      bool   `json:"isGit"`
	Branch     string `json:"branch,omitempty"`
	DirtyCount int    `json:"dirtyCount"`
}

// DiffFile summarizes a changed file from git status.
type DiffFile struct {
	Status string `json:"status"`
	Path   string `json:"path"`
}

// DiffResult contains git status and unified diff output.
type DiffResult struct {
	Cwd       string     `json:"cwd"`
	Branch    string     `json:"branch"`
	Files     []DiffFile `json:"files"`
	Diff      string     `json:"diff"`
	Truncated bool       `json:"truncated"`
}

// Manager safely operates within a configured root directory.
type Manager struct {
	root string

	ghMu       sync.Mutex
	ghRepos    []GHRepo
	ghCachedAt time.Time

	ghLoginMu    sync.Mutex
	ghLoginCmd   *exec.Cmd
	ghLoginState GHDeviceLoginState
}

func NewManager(root string) (*Manager, error) {
	abs, err := filepath.Abs(root)
	if err != nil {
		return nil, err
	}
	if resolved, err := filepath.EvalSymlinks(abs); err == nil {
		abs = resolved
	}
	return &Manager{root: abs}, nil
}

func (m *Manager) Root() string {
	return m.root
}

// Resolve verifies that p is confined within the workspace root (including symlinks).
func (m *Manager) Resolve(p string) (string, error) {
	if strings.TrimSpace(p) == "" {
		return m.root, nil
	}
	candidate := p
	if !filepath.IsAbs(candidate) {
		candidate = filepath.Join(m.root, candidate)
	}
	cleaned := filepath.Clean(candidate)
	if resolved, err := filepath.EvalSymlinks(cleaned); err == nil {
		if !isWithin(m.root, resolved) {
			return "", ErrInvalidPath
		}
		return resolved, nil
	}
	// If path doesn't exist yet, resolve its nearest existing ancestor and re-join the tail.
	var tail []string
	cur := cleaned
	for {
		parent := filepath.Dir(cur)
		tail = append([]string{filepath.Base(cur)}, tail...)
		if parent == cur {
			return "", ErrInvalidPath
		}
		if resolved, err := filepath.EvalSymlinks(parent); err == nil {
			joined := filepath.Join(append([]string{resolved}, tail...)...)
			if !isWithin(m.root, joined) {
				return "", ErrInvalidPath
			}
			return joined, nil
		}
		cur = parent
	}
}

func isWithin(root, target string) bool {
	rel, err := filepath.Rel(root, target)
	if err != nil {
		return false
	}
	return rel == "." || (rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)))
}

// List returns subdirectories inside the workspace root with git metadata.
func (m *Manager) List(ctx context.Context) ([]Info, error) {
	if err := os.MkdirAll(m.root, 0o755); err != nil {
		return nil, err
	}
	entries, err := os.ReadDir(m.root)
	if err != nil {
		return nil, err
	}
	var out []Info
	for _, e := range entries {
		if !e.IsDir() || strings.HasPrefix(e.Name(), ".") {
			continue
		}
		full := filepath.Join(m.root, e.Name())
		info := Info{
			Name: e.Name(),
			Path: full,
		}
		if _, err := os.Stat(filepath.Join(full, ".git")); err == nil {
			info.IsGit = true
			info.Branch = gitBranch(ctx, full)
			info.DirtyCount = gitDirtyCount(ctx, full)
		}
		out = append(out, info)
	}
	sort.Slice(out, func(i, j int) bool { return strings.ToLower(out[i].Name) < strings.ToLower(out[j].Name) })
	if out == nil {
		out = []Info{}
	}
	return out, nil
}

// CreateOrClone creates an empty workspace directory or clones gitURL into name.
func (m *Manager) CreateOrClone(ctx context.Context, name, gitURL string) (Info, error) {
	name = strings.TrimSpace(name)
	gitURL = strings.TrimSpace(gitURL)
	if name == "" && gitURL != "" {
		base := strings.TrimSuffix(filepath.Base(gitURL), ".git")
		name = base
	}
	if !validNameRe.MatchString(name) || name == "." || name == ".." {
		return Info{}, fmt.Errorf("invalid workspace name %q", name)
	}
	if err := os.MkdirAll(m.root, 0o755); err != nil {
		return Info{}, err
	}
	target, err := m.Resolve(name)
	if err != nil {
		return Info{}, err
	}
	if gitURL == "" {
		if err := os.MkdirAll(target, 0o755); err != nil {
			return Info{}, err
		}
		return Info{Name: name, Path: target}, nil
	}
	if !strings.HasPrefix(gitURL, "https://") && !strings.HasPrefix(gitURL, "http://") && !strings.HasPrefix(gitURL, "git@") && !strings.HasPrefix(gitURL, "ssh://") {
		return Info{}, errors.New("git URL must use https://, http://, ssh://, or git@")
	}
	cctx, cancel := context.WithTimeout(ctx, 2*time.Minute)
	defer cancel()
	cmd := exec.CommandContext(cctx, "git", "clone", "--", gitURL, target)
	out, err := cmd.CombinedOutput()
	if err != nil {
		return Info{}, fmt.Errorf("git clone failed: %s", strings.TrimSpace(string(out)))
	}
	return Info{
		Name:   name,
		Path:   target,
		IsGit:  true,
		Branch: gitBranch(ctx, target),
	}, nil
}

// GitDiff returns status entries and unified diff for a workspace folder.
func (m *Manager) GitDiff(ctx context.Context, cwd string) (DiffResult, error) {
	dir, err := m.Resolve(cwd)
	if err != nil {
		return DiffResult{}, err
	}
	res := DiffResult{
		Cwd:   dir,
		Files: []DiffFile{},
	}
	res.Branch = gitBranch(ctx, dir)

	cctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	statusOut, err := exec.CommandContext(cctx, "git", "-C", dir, "status", "--porcelain=v1").Output()
	if err != nil {
		return res, fmt.Errorf("not a git repository or git status failed: %w", err)
	}
	sc := bufio.NewScanner(bytes.NewReader(statusOut))
	for sc.Scan() {
		line := sc.Text()
		if len(line) < 4 {
			continue
		}
		st := strings.TrimSpace(line[:2])
		p := strings.TrimSpace(line[3:])
		res.Files = append(res.Files, DiffFile{Status: st, Path: p})
	}

	diffOut, err := exec.CommandContext(cctx, "git", "-C", dir, "diff", "HEAD").Output()
	if err != nil {
		// Repository may not have any commits yet; fall back to unstaged diff.
		diffOut, _ = exec.CommandContext(cctx, "git", "-C", dir, "diff").Output()
	}
	if len(diffOut) > maxDiffBytes {
		res.Diff = string(diffOut[:maxDiffBytes])
		res.Truncated = true
	} else {
		res.Diff = string(diffOut)
	}
	return res, nil
}

// SearchFiles finds files matching query inside cwd (uses rg when available).
func (m *Manager) SearchFiles(ctx context.Context, cwd, query string, limit int) ([]string, error) {
	dir, err := m.Resolve(cwd)
	if err != nil {
		return nil, err
	}
	if limit <= 0 || limit > 100 {
		limit = 30
	}
	var all []string
	if _, err := exec.LookPath("rg"); err == nil {
		cctx, cancel := context.WithTimeout(ctx, 5*time.Second)
		defer cancel()
		cmd := exec.CommandContext(cctx, "rg", "--files", "--hidden", "--glob", "!.git", "--glob", "!node_modules", "--glob", "!vendor")
		cmd.Dir = dir
		if out, err := cmd.Output(); err == nil {
			for _, line := range strings.Split(strings.TrimSpace(string(out)), "\n") {
				if line != "" {
					all = append(all, line)
				}
			}
		}
	}
	if len(all) == 0 {
		_ = filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
			if err != nil {
				return nil
			}
			if d.IsDir() {
				name := d.Name()
				if name == ".git" || name == "node_modules" || name == "vendor" || name == "dist" {
					return filepath.SkipDir
				}
				return nil
			}
			if rel, err := filepath.Rel(dir, path); err == nil {
				all = append(all, filepath.ToSlash(rel))
			}
			if len(all) >= 5000 {
				return filepath.SkipAll
			}
			return nil
		})
	}

	q := strings.ToLower(strings.TrimSpace(query))
	type scored struct {
		path  string
		score int
	}
	var matches []scored
	for _, p := range all {
		lp := strings.ToLower(p)
		if q == "" {
			matches = append(matches, scored{path: p, score: len(p)})
			continue
		}
		base := strings.ToLower(filepath.Base(p))
		if idx := strings.Index(base, q); idx >= 0 {
			matches = append(matches, scored{path: p, score: idx * 2})
		} else if idx := strings.Index(lp, q); idx >= 0 {
			matches = append(matches, scored{path: p, score: 100 + idx})
		}
	}
	sort.Slice(matches, func(i, j int) bool {
		if matches[i].score != matches[j].score {
			return matches[i].score < matches[j].score
		}
		return matches[i].path < matches[j].path
	})
	if len(matches) > limit {
		matches = matches[:limit]
	}
	out := make([]string, 0, len(matches))
	for _, m := range matches {
		out = append(out, m.path)
	}
	return out, nil
}

func gitBranch(ctx context.Context, dir string) string {
	cctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	out, err := exec.CommandContext(cctx, "git", "-C", dir, "rev-parse", "--abbrev-ref", "HEAD").Output()
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(out))
}

func gitDirtyCount(ctx context.Context, dir string) int {
	cctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	out, err := exec.CommandContext(cctx, "git", "-C", dir, "status", "--porcelain=v1").Output()
	if err != nil {
		return 0
	}
	trimmed := strings.TrimSpace(string(out))
	if trimmed == "" {
		return 0
	}
	return len(strings.Split(trimmed, "\n"))
}
