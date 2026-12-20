package workspace

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"
)

var (
	validBranchRe = regexp.MustCompile(`^[a-zA-Z0-9._/-]+$`)
	validGHRepoRe = regexp.MustCompile(`^[a-zA-Z0-9._-]+/[a-zA-Z0-9._-]+$`)
	sanitizeRe    = regexp.MustCompile(`[^a-zA-Z0-9._-]+`)
)

// GitStatus summarizes GitHub CLI auth and global git identity.
type GitStatus struct {
	SignedIn bool   `json:"signedIn"`
	Login    string `json:"login,omitempty"`
	ViaEnv   bool   `json:"viaEnv"`
	GitName  string `json:"gitName,omitempty"`
	GitEmail string `json:"gitEmail,omitempty"`
}

// GHRepo describes a repository returned by `gh repo list`.
type GHRepo struct {
	NameWithOwner string `json:"nameWithOwner"`
	Name          string `json:"name"`
	URL           string `json:"url"`
	IsPrivate     bool   `json:"isPrivate"`
	DefaultBranch string `json:"defaultBranch"`
	UpdatedAt     string `json:"updatedAt"`
	Description   string `json:"description"`
	LocalPath     string `json:"localPath,omitempty"`
}

// BranchList lists available git branches for a workspace.
type BranchList struct {
	IsGit    bool     `json:"isGit"`
	Current  string   `json:"current"`
	Branches []string `json:"branches"`
}

// PrepareOptions configures branch checkout, pull, creation, or isolated worktree setup.
type PrepareOptions struct {
	Cwd         string `json:"cwd"`
	Branch      string `json:"branch"`
	NewBranch   string `json:"newBranch"`
	Pull        bool   `json:"pull"`
	UseWorktree bool   `json:"useWorktree"`
}

func ValidateBranch(name string) error {
	b := strings.TrimSpace(name)
	if b == "" || len(b) > 200 {
		return fmt.Errorf("invalid branch name %q", name)
	}
	if strings.HasPrefix(b, "-") || strings.HasPrefix(b, "/") || strings.HasSuffix(b, "/") ||
		strings.HasSuffix(b, ".lock") || strings.Contains(b, "..") || strings.Contains(b, "//") ||
		!validBranchRe.MatchString(b) {
		return fmt.Errorf("invalid branch name %q", name)
	}
	return nil
}

func ValidateGHRepo(slug string) error {
	s := strings.TrimSpace(slug)
	if s == "" || len(s) > 200 || strings.Contains(s, "..") || !validGHRepoRe.MatchString(s) {
		return fmt.Errorf("invalid GitHub repo %q (expected owner/repo)", slug)
	}
	return nil
}

func (m *Manager) GitStatus(ctx context.Context) GitStatus {
	st := GitStatus{
		ViaEnv:   strings.TrimSpace(os.Getenv("GH_TOKEN")) != "" || strings.TrimSpace(os.Getenv("GITHUB_TOKEN")) != "",
		GitName:  gitGlobalConfig(ctx, "user.name"),
		GitEmail: gitGlobalConfig(ctx, "user.email"),
	}
	if _, err := exec.LookPath("gh"); err != nil {
		return st
	}
	cctx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()
	if err := exec.CommandContext(cctx, "gh", "auth", "status", "--hostname", "github.com").Run(); err != nil {
		return st
	}
	st.SignedIn = true
	if out, err := exec.CommandContext(cctx, "gh", "api", "user", "--jq", ".login").Output(); err == nil {
		st.Login = strings.TrimSpace(string(out))
	}
	return st
}

// GHLoginWithToken authenticates `gh` via stdin (never argv), sets up git credential helper,
// and configures global git user.name / user.email.
func (m *Manager) GHLoginWithToken(ctx context.Context, token, gitName, gitEmail string) (GitStatus, error) {
	token = strings.TrimSpace(token)
	if token == "" {
		return GitStatus{}, errors.New("GitHub token is required")
	}
	if _, err := exec.LookPath("gh"); err != nil {
		return GitStatus{}, errors.New("gh CLI is not installed")
	}
	cctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()

	cmd := exec.CommandContext(cctx, "gh", "auth", "login", "--hostname", "github.com", "--with-token")
	cmd.Stdin = strings.NewReader(token + "\n")
	if out, err := cmd.CombinedOutput(); err != nil {
		return GitStatus{}, fmt.Errorf("gh auth login failed: %s", strings.TrimSpace(string(out)))
	}
	_ = exec.CommandContext(cctx, "gh", "auth", "setup-git").Run()

	// Clear cached repo list so newly authenticated repos load immediately.
	m.ghMu.Lock()
	m.ghRepos = nil
	m.ghCachedAt = time.Time{}
	m.ghMu.Unlock()

	gitName = strings.TrimSpace(gitName)
	gitEmail = strings.TrimSpace(gitEmail)
	if gitName == "" || gitEmail == "" {
		if out, err := exec.CommandContext(cctx, "gh", "api", "user").Output(); err == nil {
			var u struct {
				Login string `json:"login"`
				Name  string `json:"name"`
				Email string `json:"email"`
			}
			if json.Unmarshal(out, &u) == nil {
				if gitName == "" {
					if u.Name != "" {
						gitName = u.Name
					} else {
						gitName = u.Login
					}
				}
				if gitEmail == "" {
					if u.Email != "" {
						gitEmail = u.Email
					} else if u.Login != "" {
						gitEmail = u.Login + "@users.noreply.github.com"
					}
				}
			}
		}
	}
	if gitName != "" {
		_ = exec.CommandContext(cctx, "git", "config", "--global", "user.name", gitName).Run()
	}
	if gitEmail != "" {
		_ = exec.CommandContext(cctx, "git", "config", "--global", "user.email", gitEmail).Run()
	}
	return m.GitStatus(ctx), nil
}

func (m *Manager) GHLogout(ctx context.Context) error {
	m.ghMu.Lock()
	m.ghRepos = nil
	m.ghCachedAt = time.Time{}
	m.ghMu.Unlock()
	if _, err := exec.LookPath("gh"); err != nil {
		return nil
	}
	cctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	_ = exec.CommandContext(cctx, "gh", "auth", "logout", "--hostname", "github.com").Run()
	return nil
}

func (m *Manager) ListGHRepos(ctx context.Context, query string, forceRefresh bool) ([]GHRepo, error) {
	if _, err := exec.LookPath("gh"); err != nil {
		return nil, errors.New("gh CLI is not installed")
	}
	m.ghMu.Lock()
	cached := len(m.ghRepos) > 0 && time.Since(m.ghCachedAt) < 60*time.Second
	repos := m.ghRepos
	m.ghMu.Unlock()

	if !cached || forceRefresh {
		cctx, cancel := context.WithTimeout(ctx, 20*time.Second)
		defer cancel()
		out, err := exec.CommandContext(
			cctx, "gh", "repo", "list",
			"--limit", "100",
			"--json", "nameWithOwner,name,url,isPrivate,defaultBranchRef,updatedAt,description",
		).Output()
		if err != nil {
			var ee *exec.ExitError
			if errors.As(err, &ee) {
				return nil, fmt.Errorf("gh repo list failed: %s", strings.TrimSpace(string(ee.Stderr)))
			}
			return nil, fmt.Errorf("gh repo list failed: %w", err)
		}
		var raw []struct {
			NameWithOwner    string `json:"nameWithOwner"`
			Name             string `json:"name"`
			URL              string `json:"url"`
			IsPrivate        bool   `json:"isPrivate"`
			DefaultBranchRef *struct {
				Name string `json:"name"`
			} `json:"defaultBranchRef"`
			UpdatedAt   string `json:"updatedAt"`
			Description string `json:"description"`
		}
		if err := json.Unmarshal(bytes.TrimSpace(out), &raw); err != nil {
			return nil, fmt.Errorf("parse gh repo list: %w", err)
		}
		parsed := make([]GHRepo, 0, len(raw))
		for _, r := range raw {
			defBranch := ""
			if r.DefaultBranchRef != nil {
				defBranch = r.DefaultBranchRef.Name
			}
			parsed = append(parsed, GHRepo{
				NameWithOwner: r.NameWithOwner,
				Name:          r.Name,
				URL:           r.URL,
				IsPrivate:     r.IsPrivate,
				DefaultBranch: defBranch,
				UpdatedAt:     r.UpdatedAt,
				Description:   r.Description,
			})
		}
		m.ghMu.Lock()
		m.ghRepos = parsed
		m.ghCachedAt = time.Now()
		repos = parsed
		m.ghMu.Unlock()
	}

	q := strings.ToLower(strings.TrimSpace(query))
	out := make([]GHRepo, 0, len(repos))
	for _, r := range repos {
		if q != "" &&
			!strings.Contains(strings.ToLower(r.NameWithOwner), q) &&
			!strings.Contains(strings.ToLower(r.Description), q) {
			continue
		}
		cp := r
		localDir := filepath.Join(m.root, r.Name)
		if _, err := os.Stat(filepath.Join(localDir, ".git")); err == nil {
			cp.LocalPath = localDir
		}
		out = append(out, cp)
	}
	return out, nil
}

func (m *Manager) CloneGHRepo(ctx context.Context, ownerRepo, targetName string) (Info, error) {
	ownerRepo = strings.TrimSpace(ownerRepo)
	if err := ValidateGHRepo(ownerRepo); err != nil {
		return Info{}, err
	}
	_, repoName, _ := strings.Cut(ownerRepo, "/")
	name := strings.TrimSpace(targetName)
	if name == "" {
		name = repoName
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
	if _, err := os.Stat(filepath.Join(target, ".git")); err == nil {
		return Info{
			Name:       name,
			Path:       target,
			IsGit:      true,
			Branch:     gitBranch(ctx, target),
			DirtyCount: gitDirtyCount(ctx, target),
		}, nil
	}
	cctx, cancel := context.WithTimeout(ctx, 2*time.Minute)
	defer cancel()
	cmd := exec.CommandContext(cctx, "gh", "repo", "clone", ownerRepo, target)
	out, err := cmd.CombinedOutput()
	if err != nil {
		return Info{}, fmt.Errorf("gh repo clone failed: %s", strings.TrimSpace(string(out)))
	}
	return Info{
		Name:   name,
		Path:   target,
		IsGit:  true,
		Branch: gitBranch(ctx, target),
	}, nil
}

func (m *Manager) ListBranches(ctx context.Context, cwd string) (BranchList, error) {
	dir, err := m.Resolve(cwd)
	if err != nil {
		return BranchList{}, err
	}
	res := BranchList{Branches: []string{}}
	if _, err := os.Stat(filepath.Join(dir, ".git")); err != nil {
		return res, nil
	}
	res.IsGit = true
	res.Current = gitBranch(ctx, dir)

	cctx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()
	out, err := exec.CommandContext(cctx, "git", "-C", dir, "for-each-ref", "--format=%(refname:short)", "refs/heads", "refs/remotes/origin").Output()
	if err != nil {
		if res.Current != "" && res.Current != "HEAD" {
			res.Branches = []string{res.Current}
		}
		return res, nil
	}

	seen := map[string]bool{}
	for _, line := range strings.Split(string(out), "\n") {
		b := strings.TrimSpace(line)
		if b == "" || b == "HEAD" || b == "origin" || b == "origin/HEAD" {
			continue
		}
		b = strings.TrimPrefix(b, "origin/")
		if !seen[b] {
			seen[b] = true
			res.Branches = append(res.Branches, b)
		}
	}
	sort.Strings(res.Branches)
	return res, nil
}

// PrepareWorkspace applies optional branch checkout, pull, branch creation, or isolated worktree setup.
func (m *Manager) PrepareWorkspace(ctx context.Context, opts PrepareOptions) (Info, error) {
	dir, err := m.Resolve(opts.Cwd)
	if err != nil {
		return Info{}, err
	}
	branch := strings.TrimSpace(opts.Branch)
	newBranch := strings.TrimSpace(opts.NewBranch)
	if branch != "" {
		if err := ValidateBranch(branch); err != nil {
			return Info{}, err
		}
	}
	if newBranch != "" {
		if err := ValidateBranch(newBranch); err != nil {
			return Info{}, err
		}
	}

	cctx, cancel := context.WithTimeout(ctx, 2*time.Minute)
	defer cancel()

	if opts.UseWorktree {
		targetBranch := newBranch
		if targetBranch == "" {
			targetBranch = branch
		}
		if targetBranch == "" {
			return Info{}, errors.New("branch or newBranch is required when creating a git worktree")
		}
		if opts.Pull {
			_ = exec.CommandContext(cctx, "git", "-C", dir, "fetch", "--prune", "origin").Run()
		}
		wtRoot := filepath.Join(m.root, ".worktrees")
		if err := os.MkdirAll(wtRoot, 0o755); err != nil {
			return Info{}, err
		}
		repoBase := filepath.Base(dir)
		slug := sanitizeRe.ReplaceAllString(targetBranch, "-")
		wtName := fmt.Sprintf("%s-%s-%d", repoBase, strings.Trim(slug, "-"), time.Now().Unix())
		wtPath, err := m.Resolve(filepath.Join(".worktrees", wtName))
		if err != nil {
			return Info{}, err
		}

		args := []string{"-C", dir, "worktree", "add"}
		if newBranch != "" {
			args = append(args, "-b", newBranch, wtPath)
			if branch != "" {
				args = append(args, branch)
			}
		} else {
			args = append(args, wtPath, branch)
		}
		if out, err := exec.CommandContext(cctx, "git", args...).CombinedOutput(); err != nil {
			return Info{}, fmt.Errorf("git worktree add failed: %s", strings.TrimSpace(string(out)))
		}
		return Info{
			Name:   wtName,
			Path:   wtPath,
			IsGit:  true,
			Branch: gitBranch(ctx, wtPath),
		}, nil
	}

	if branch != "" {
		if out, err := exec.CommandContext(cctx, "git", "-C", dir, "checkout", branch).CombinedOutput(); err != nil {
			return Info{}, fmt.Errorf("git checkout failed: %s", strings.TrimSpace(string(out)))
		}
	}
	if opts.Pull {
		if out, err := exec.CommandContext(cctx, "git", "-C", dir, "pull", "--ff-only").CombinedOutput(); err != nil {
			return Info{}, fmt.Errorf("git pull failed: %s", strings.TrimSpace(string(out)))
		}
	}
	if newBranch != "" {
		if out, err := exec.CommandContext(cctx, "git", "-C", dir, "checkout", "-b", newBranch).CombinedOutput(); err != nil {
			return Info{}, fmt.Errorf("git checkout -b failed: %s", strings.TrimSpace(string(out)))
		}
	}
	return Info{
		Name:       filepath.Base(dir),
		Path:       dir,
		IsGit:      true,
		Branch:     gitBranch(ctx, dir),
		DirtyCount: gitDirtyCount(ctx, dir),
	}, nil
}

func gitGlobalConfig(ctx context.Context, key string) string {
	cctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	out, err := exec.CommandContext(cctx, "git", "config", "--global", key).Output()
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(out))
}
