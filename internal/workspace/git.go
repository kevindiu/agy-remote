package workspace

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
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
	validBranchRe   = regexp.MustCompile(`^[a-zA-Z0-9._/-]+$`)
	validGHRepoRe   = regexp.MustCompile(`^[a-zA-Z0-9._-]+/[a-zA-Z0-9._-]+$`)
	sanitizeRe      = regexp.MustCompile(`[^a-zA-Z0-9._-]+`)
	ghDeviceCodeRe  = regexp.MustCompile(`\b[A-Z0-9]{4}-[A-Z0-9]{4}\b`)
	ghDeviceURLRe   = regexp.MustCompile(`https://github\.com/login/device[^\s"'<>]*`)
)

// GHDeviceLoginState tracks the headless `gh auth login --web` device code flow.
type GHDeviceLoginState struct {
	Status  string `json:"status"` // "idle" | "starting" | "waiting_browser" | "done" | "failed"
	Code    string `json:"code,omitempty"`
	URL     string `json:"url,omitempty"`
	Message string `json:"message,omitempty"`
}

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

	m.clearGHCache()
	m.configureGitAuthor(cctx, gitName, gitEmail)
	return m.GitStatus(ctx), nil
}

func (m *Manager) clearGHCache() {
	m.ghMu.Lock()
	m.ghRepos = nil
	m.ghCachedAt = time.Time{}
	m.ghMu.Unlock()
}

func (m *Manager) configureGitAuthor(ctx context.Context, gitName, gitEmail string) {
	gitName = strings.TrimSpace(gitName)
	gitEmail = strings.TrimSpace(gitEmail)
	if gitName == "" || gitEmail == "" {
		if out, err := exec.CommandContext(ctx, "gh", "api", "user").Output(); err == nil {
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
		_ = exec.CommandContext(ctx, "git", "config", "--global", "user.name", gitName).Run()
	}
	if gitEmail != "" {
		_ = exec.CommandContext(ctx, "git", "config", "--global", "user.email", gitEmail).Run()
	}
}

func (m *Manager) GetGHDeviceLoginState() GHDeviceLoginState {
	m.ghLoginMu.Lock()
	defer m.ghLoginMu.Unlock()
	if m.ghLoginState.Status == "" {
		return GHDeviceLoginState{Status: "idle"}
	}
	return m.ghLoginState
}

func parseGHDeviceLine(line string) (code, url string) {
	code = ghDeviceCodeRe.FindString(line)
	url = ghDeviceURLRe.FindString(line)
	return code, url
}

// StartGHDeviceLogin runs headless `gh auth login --web` (device code flow) so users can sign in
// directly from the UI without creating a Personal Access Token manually.
func (m *Manager) StartGHDeviceLogin(ctx context.Context) (GHDeviceLoginState, error) {
	if _, err := exec.LookPath("gh"); err != nil {
		return m.failGHDevice("gh CLI is not installed"), errors.New("gh CLI is not installed")
	}

	m.ghLoginMu.Lock()
	if m.ghLoginCmd != nil && m.ghLoginCmd.Process != nil {
		_ = m.ghLoginCmd.Process.Kill()
		m.ghLoginCmd = nil
	}
	m.ghLoginState = GHDeviceLoginState{
		Status: "starting",
		URL:    "https://github.com/login/device",
	}
	m.ghLoginMu.Unlock()

	cmd := exec.Command("gh", "auth", "login", "--hostname", "github.com", "--git-protocol", "https", "--web", "--scopes", "repo,read:org")
	cmd.Env = append(os.Environ(), "GH_BROWSER=true", "BROWSER=true", "NO_COLOR=1", "GH_FORCE_TTY=0")

	stdin, err := cmd.StdinPipe()
	if err != nil {
		return m.failGHDevice(err.Error()), err
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		_ = stdin.Close()
		return m.failGHDevice(err.Error()), err
	}
	stderr, err := cmd.StderrPipe()
	if err != nil {
		_ = stdin.Close()
		_ = stdout.Close()
		return m.failGHDevice(err.Error()), err
	}
	if err := cmd.Start(); err != nil {
		_ = stdin.Close()
		return m.failGHDevice(err.Error()), err
	}

	m.ghLoginMu.Lock()
	m.ghLoginCmd = cmd
	m.ghLoginState.Status = "waiting_browser"
	m.ghLoginMu.Unlock()

	readyCh := make(chan struct{}, 1)
	var outBuf bytes.Buffer
	var bufMu sync.Mutex
	var enterOnce sync.Once

	scan := func(r io.Reader) {
		br := bufio.NewReader(r)
		for {
			line, err := br.ReadBytes('\n')
			if len(line) > 0 {
				s := string(line)
				bufMu.Lock()
				if outBuf.Len() < 8192 {
					outBuf.WriteString(s)
				}
				bufMu.Unlock()

				code, url := parseGHDeviceLine(s)
				if code != "" || url != "" {
					m.ghLoginMu.Lock()
					if code != "" && m.ghLoginState.Code == "" {
						m.ghLoginState.Code = code
						select {
						case readyCh <- struct{}{}:
						default:
						}
						enterOnce.Do(func() {
							_, _ = io.WriteString(stdin, "\n")
						})
					}
					if url != "" {
						m.ghLoginState.URL = url
					}
					m.ghLoginMu.Unlock()
				} else if strings.Contains(strings.ToLower(s), "press enter") {
					enterOnce.Do(func() {
						_, _ = io.WriteString(stdin, "\n")
					})
				}
			}
			if err != nil {
				return
			}
		}
	}
	go scan(stdout)
	go scan(stderr)

	go func() {
		err := cmd.Wait()
		_ = stdin.Close()
		m.ghLoginMu.Lock()
		if m.ghLoginCmd != cmd {
			m.ghLoginMu.Unlock()
			return
		}
		m.ghLoginCmd = nil
		if err == nil {
			m.ghLoginState.Status = "done"
			m.ghLoginState.Message = "Connected to GitHub"
			m.ghLoginMu.Unlock()
			setupCtx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
			defer cancel()
			_ = exec.CommandContext(setupCtx, "gh", "auth", "setup-git").Run()
			m.clearGHCache()
			m.configureGitAuthor(setupCtx, "", "")
			return
		}
		bufMu.Lock()
		msg := strings.TrimSpace(outBuf.String())
		bufMu.Unlock()
		if msg == "" {
			msg = err.Error()
		}
		m.ghLoginState.Status = "failed"
		m.ghLoginState.Message = msg
		m.ghLoginMu.Unlock()
	}()

	waitCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	select {
	case <-readyCh:
	case <-waitCtx.Done():
	}
	return m.GetGHDeviceLoginState(), nil
}

func (m *Manager) failGHDevice(msg string) GHDeviceLoginState {
	m.ghLoginMu.Lock()
	defer m.ghLoginMu.Unlock()
	m.ghLoginState = GHDeviceLoginState{Status: "failed", Message: msg}
	return m.ghLoginState
}

// CreateGHRepo creates a new GitHub repository via `gh repo create` and clones it into WORKSPACES_DIR.
func (m *Manager) CreateGHRepo(ctx context.Context, name, description string, private bool) (Info, error) {
	name = strings.TrimSpace(name)
	description = strings.TrimSpace(description)
	if !validNameRe.MatchString(name) || name == "." || name == ".." {
		return Info{}, fmt.Errorf("invalid repository name %q", name)
	}
	if _, err := exec.LookPath("gh"); err != nil {
		return Info{}, errors.New("gh CLI is not installed")
	}
	if err := os.MkdirAll(m.root, 0o755); err != nil {
		return Info{}, err
	}
	target, err := m.Resolve(name)
	if err != nil {
		return Info{}, err
	}
	if _, err := os.Stat(target); err == nil {
		return Info{}, fmt.Errorf("workspace %q already exists locally", name)
	}

	args := []string{"repo", "create", name, "--clone"}
	if private {
		args = append(args, "--private")
	} else {
		args = append(args, "--public")
	}
	if description != "" {
		args = append(args, "--description", description)
	}

	cctx, cancel := context.WithTimeout(ctx, 2*time.Minute)
	defer cancel()
	cmd := exec.CommandContext(cctx, "gh", args...)
	cmd.Dir = m.root
	if out, err := cmd.CombinedOutput(); err != nil {
		return Info{}, fmt.Errorf("gh repo create failed: %s", strings.TrimSpace(string(out)))
	}
	m.clearGHCache()
	return Info{
		Name:   name,
		Path:   target,
		IsGit:  true,
		Branch: gitBranch(ctx, target),
	}, nil
}

// PullWorkspace runs `git pull --ff-only` inside a confined workspace directory.
func (m *Manager) PullWorkspace(ctx context.Context, cwd string) (Info, error) {
	dir, err := m.Resolve(cwd)
	if err != nil {
		return Info{}, err
	}
	cctx, cancel := context.WithTimeout(ctx, 2*time.Minute)
	defer cancel()
	if out, err := exec.CommandContext(cctx, "git", "-C", dir, "pull", "--ff-only").CombinedOutput(); err != nil {
		return Info{}, fmt.Errorf("git pull failed: %s", strings.TrimSpace(string(out)))
	}
	return Info{
		Name:       filepath.Base(dir),
		Path:       dir,
		IsGit:      true,
		Branch:     gitBranch(ctx, dir),
		DirtyCount: gitDirtyCount(ctx, dir),
	}, nil
}

// DeleteLocalWorkspace removes ONLY a local directory inside WORKSPACES_DIR (never the root itself).
func (m *Manager) DeleteLocalWorkspace(_ context.Context, cwd string) error {
	dir, err := m.Resolve(cwd)
	if err != nil {
		return err
	}
	if dir == m.root {
		return errors.New("cannot delete workspace root directory")
	}
	return os.RemoveAll(dir)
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
