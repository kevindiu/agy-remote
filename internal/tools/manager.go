package tools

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
	"regexp"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

var (
	validToolRe    = regexp.MustCompile(`^[a-zA-Z0-9._:/-]+$`)
	validVersionRe = regexp.MustCompile(`^[a-zA-Z0-9._+@/-]+$`)
	ErrInvalidArg  = errors.New("invalid tool or version identifier")
	ErrNotAvail    = errors.New("mise binary not found")
)

const (
	maxLogBytes = 32 * 1024
	maxJobsKept = 20
)

// InstalledTool describes a globally configured/installed tool reported by `mise ls --global --json`.
type InstalledTool struct {
	Name             string `json:"name"`
	Version          string `json:"version"`
	RequestedVersion string `json:"requestedVersion"`
	Installed        bool   `json:"installed"`
	Active           bool   `json:"active"`
	InstallPath      string `json:"installPath,omitempty"`
}

// OutdatedTool describes an available update reported by `mise outdated --json`.
type OutdatedTool struct {
	Name      string `json:"name"`
	Requested string `json:"requested"`
	Current   string `json:"current"`
	Bump      string `json:"bump,omitempty"`
	Latest    string `json:"latest"`
}

// RegistryTool describes an entry returned by `mise registry`.
type RegistryTool struct {
	Name    string `json:"name"`
	Backend string `json:"backend,omitempty"`
}

// Job tracks an asynchronous mutating `mise` operation.
type Job struct {
	ID         string     `json:"id"`
	Action     string     `json:"action"` // "install" | "remove" | "upgrade" | "prune"
	Target     string     `json:"target"`
	Status     string     `json:"status"` // "running" | "succeeded" | "failed"
	Log        string     `json:"log"`
	Error      string     `json:"error,omitempty"`
	StartedAt  time.Time  `json:"startedAt"`
	FinishedAt *time.Time `json:"finishedAt,omitempty"`
}

// Manager wraps the `mise` CLI for safe, serialized global toolchain management.
type Manager struct {
	bin string

	OnJobUpdate func(job Job)

	jobSeq atomic.Int64
	opMu   sync.Mutex // serializes mutating mise commands
	jobsMu sync.RWMutex
	jobs   []Job

	regMu      sync.Mutex
	regEntries []RegistryTool
	regLoaded  time.Time
}

func NewManager(bin string) *Manager {
	if strings.TrimSpace(bin) == "" {
		bin = "mise"
	}
	return &Manager{bin: bin}
}

func (m *Manager) Available() bool {
	_, err := exec.LookPath(m.bin)
	return err == nil
}

func ValidateTool(tool string) error {
	t := strings.TrimSpace(tool)
	if t == "" || len(t) > 128 || strings.HasPrefix(t, "-") || strings.Contains(t, "..") || !validToolRe.MatchString(t) {
		return fmt.Errorf("%w: tool %q", ErrInvalidArg, tool)
	}
	return nil
}

func ValidateVersion(version string) error {
	v := strings.TrimSpace(version)
	if v == "" {
		return nil
	}
	if len(v) > 64 || strings.HasPrefix(v, "-") || strings.Contains(v, "..") || !validVersionRe.MatchString(v) {
		return fmt.Errorf("%w: version %q", ErrInvalidArg, version)
	}
	return nil
}

func (m *Manager) miseEnv() []string {
	return append(os.Environ(), "MISE_YES=1", "MISE_COLOR=0", "NO_COLOR=1")
}

// List runs `mise ls --global --json` and returns normalized entries.
func (m *Manager) List(ctx context.Context) ([]InstalledTool, error) {
	if !m.Available() {
		return []InstalledTool{}, ErrNotAvail
	}
	cctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()

	cmd := exec.CommandContext(cctx, m.bin, "ls", "--global", "--json")
	cmd.Env = m.miseEnv()
	out, err := cmd.Output()
	if err != nil {
		var ee *exec.ExitError
		if errors.As(err, &ee) {
			return nil, fmt.Errorf("mise ls failed: %s", strings.TrimSpace(string(ee.Stderr)))
		}
		return nil, fmt.Errorf("mise ls failed: %w", err)
	}
	return parseListJSON(out)
}

func parseListJSON(data []byte) ([]InstalledTool, error) {
	trimmed := bytes.TrimSpace(data)
	if len(trimmed) == 0 || bytes.Equal(trimmed, []byte("{}")) {
		return []InstalledTool{}, nil
	}
	var raw map[string][]struct {
		Version          string `json:"version"`
		RequestedVersion string `json:"requested_version"`
		InstallPath      string `json:"install_path"`
		Installed        bool   `json:"installed"`
		Active           bool   `json:"active"`
	}
	if err := json.Unmarshal(trimmed, &raw); err != nil {
		return nil, fmt.Errorf("parse mise ls json: %w", err)
	}
	out := make([]InstalledTool, 0, len(raw))
	for name, entries := range raw {
		for _, e := range entries {
			out = append(out, InstalledTool{
				Name:             name,
				Version:          e.Version,
				RequestedVersion: e.RequestedVersion,
				Installed:        e.Installed,
				Active:           e.Active,
				InstallPath:      e.InstallPath,
			})
		}
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Name != out[j].Name {
			return out[i].Name < out[j].Name
		}
		return out[i].Version > out[j].Version
	})
	return out, nil
}

// CheckOutdated runs `mise outdated --json` (and optionally `--bump`).
func (m *Manager) CheckOutdated(ctx context.Context, bump bool) ([]OutdatedTool, error) {
	if !m.Available() {
		return []OutdatedTool{}, ErrNotAvail
	}
	cctx, cancel := context.WithTimeout(ctx, 45*time.Second)
	defer cancel()

	args := []string{"outdated", "--json"}
	if bump {
		args = append(args, "--bump")
	}
	cmd := exec.CommandContext(cctx, m.bin, args...)
	cmd.Env = m.miseEnv()
	out, err := cmd.Output()
	if err != nil {
		var ee *exec.ExitError
		if errors.As(err, &ee) {
			return nil, fmt.Errorf("mise outdated failed: %s", strings.TrimSpace(string(ee.Stderr)))
		}
		return nil, fmt.Errorf("mise outdated failed: %w", err)
	}
	return parseOutdatedJSON(out)
}

func parseOutdatedJSON(data []byte) ([]OutdatedTool, error) {
	trimmed := bytes.TrimSpace(data)
	if len(trimmed) == 0 || bytes.Equal(trimmed, []byte("{}")) {
		return []OutdatedTool{}, nil
	}
	var raw map[string]struct {
		Name      string `json:"name"`
		Requested string `json:"requested"`
		Current   string `json:"current"`
		Bump      string `json:"bump"`
		Latest    string `json:"latest"`
	}
	if err := json.Unmarshal(trimmed, &raw); err != nil {
		return nil, fmt.Errorf("parse mise outdated json: %w", err)
	}
	out := make([]OutdatedTool, 0, len(raw))
	for k, e := range raw {
		name := e.Name
		if name == "" {
			name = k
		}
		out = append(out, OutdatedTool{
			Name:      name,
			Requested: e.Requested,
			Current:   e.Current,
			Bump:      e.Bump,
			Latest:    e.Latest,
		})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out, nil
}

// SearchRegistry searches the cached `mise registry` output case-insensitively.
func (m *Manager) SearchRegistry(ctx context.Context, query string, limit int) ([]RegistryTool, error) {
	if !m.Available() {
		return []RegistryTool{}, ErrNotAvail
	}
	if limit <= 0 || limit > 100 {
		limit = 30
	}

	m.regMu.Lock()
	cached := len(m.regEntries) > 0 && time.Since(m.regLoaded) < time.Hour
	entries := m.regEntries
	m.regMu.Unlock()

	if !cached {
		cctx, cancel := context.WithTimeout(ctx, 20*time.Second)
		defer cancel()
		cmd := exec.CommandContext(cctx, m.bin, "registry")
		cmd.Env = m.miseEnv()
		out, err := cmd.Output()
		if err != nil {
			return nil, fmt.Errorf("mise registry failed: %w", err)
		}
		parsed := make([]RegistryTool, 0, 256)
		sc := bufio.NewScanner(bytes.NewReader(out))
		for sc.Scan() {
			fields := strings.Fields(sc.Text())
			if len(fields) == 0 {
				continue
			}
			rt := RegistryTool{Name: fields[0]}
			if len(fields) > 1 {
				rt.Backend = strings.Join(fields[1:], " ")
			}
			parsed = append(parsed, rt)
		}
		m.regMu.Lock()
		m.regEntries = parsed
		m.regLoaded = time.Now()
		entries = parsed
		m.regMu.Unlock()
	}

	q := strings.ToLower(strings.TrimSpace(query))
	type scored struct {
		rt    RegistryTool
		score int
	}
	var matches []scored
	for _, rt := range entries {
		ln := strings.ToLower(rt.Name)
		if q == "" {
			matches = append(matches, scored{rt: rt, score: 0})
			continue
		}
		if ln == q {
			matches = append(matches, scored{rt: rt, score: -10})
		} else if strings.HasPrefix(ln, q) {
			matches = append(matches, scored{rt: rt, score: len(ln)})
		} else if strings.Contains(ln, q) {
			matches = append(matches, scored{rt: rt, score: 100 + len(ln)})
		}
	}
	sort.Slice(matches, func(i, j int) bool {
		if matches[i].score != matches[j].score {
			return matches[i].score < matches[j].score
		}
		return matches[i].rt.Name < matches[j].rt.Name
	})
	if len(matches) > limit {
		matches = matches[:limit]
	}
	res := make([]RegistryTool, 0, len(matches))
	for _, s := range matches {
		res = append(res, s.rt)
	}
	return res, nil
}

// ListRemoteVersions runs `mise ls-remote <tool>` and returns newest versions first.
func (m *Manager) ListRemoteVersions(ctx context.Context, tool string, limit int) ([]string, error) {
	if err := ValidateTool(tool); err != nil {
		return nil, err
	}
	if !m.Available() {
		return []string{}, ErrNotAvail
	}
	if limit <= 0 || limit > 100 {
		limit = 30
	}
	cctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	cmd := exec.CommandContext(cctx, m.bin, "ls-remote", strings.TrimSpace(tool))
	cmd.Env = m.miseEnv()
	out, err := cmd.Output()
	if err != nil {
		return nil, fmt.Errorf("mise ls-remote %s failed: %w", tool, err)
	}
	lines := strings.Split(strings.TrimSpace(string(out)), "\n")
	// Reverse so latest versions appear first.
	res := make([]string, 0, limit)
	for i := len(lines) - 1; i >= 0 && len(res) < limit; i-- {
		v := strings.TrimSpace(lines[i])
		if v != "" {
			res = append(res, v)
		}
	}
	return res, nil
}

func (m *Manager) ListJobs() []Job {
	m.jobsMu.RLock()
	defer m.jobsMu.RUnlock()
	out := make([]Job, len(m.jobs))
	copy(out, m.jobs)
	return out
}

func (m *Manager) StartInstall(tool, version string) (Job, error) {
	tool = strings.TrimSpace(tool)
	version = strings.TrimSpace(version)
	if err := ValidateTool(tool); err != nil {
		return Job{}, err
	}
	if err := ValidateVersion(version); err != nil {
		return Job{}, err
	}
	if version == "" {
		version = "latest"
	}
	spec := tool + "@" + version
	return m.enqueue("install", spec, [][]string{
		{"use", "-g", spec},
		{"reshim"},
	}), nil
}

func (m *Manager) StartRemove(tool string) (Job, error) {
	tool = strings.TrimSpace(tool)
	if err := ValidateTool(tool); err != nil {
		return Job{}, err
	}
	return m.enqueue("remove", tool, [][]string{
		{"unuse", "-g", tool},
		{"reshim"},
	}), nil
}

func (m *Manager) StartUpgrade(tool string, bump bool) (Job, error) {
	tool = strings.TrimSpace(tool)
	if tool != "" {
		if err := ValidateTool(tool); err != nil {
			return Job{}, err
		}
	}
	args := []string{"upgrade"}
	if bump {
		args = append(args, "--bump")
	}
	target := "all"
	if tool != "" {
		args = append(args, tool)
		target = tool
	}
	if bump {
		target += " (bump)"
	}
	return m.enqueue("upgrade", target, [][]string{
		args,
		{"reshim"},
	}), nil
}

func (m *Manager) StartPrune() Job {
	return m.enqueue("prune", "unused versions", [][]string{
		{"prune", "-y"},
	})
}

// RestoreMissing inspects global mise config and asynchronously installs any missing tools
// (e.g. after recreating the tools volume or restoring config.toml on a new host).
func (m *Manager) RestoreMissing(ctx context.Context) (Job, bool, error) {
	if !m.Available() {
		return Job{}, false, nil
	}
	list, err := m.List(ctx)
	if err != nil {
		return Job{}, false, err
	}
	missing := 0
	for _, t := range list {
		if !t.Installed {
			missing++
		}
	}
	if missing == 0 {
		return Job{}, false, nil
	}
	job := m.enqueue("restore", fmt.Sprintf("%d missing tool(s)", missing), [][]string{
		{"install"},
		{"reshim"},
	})
	return job, true, nil
}

func (m *Manager) enqueue(action, target string, commands [][]string) Job {
	id := fmt.Sprintf("job-%d-%d", time.Now().Unix(), m.jobSeq.Add(1))
	job := Job{
		ID:        id,
		Action:    action,
		Target:    target,
		Status:    "running",
		StartedAt: time.Now().UTC(),
	}

	m.jobsMu.Lock()
	m.jobs = append([]Job{job}, m.jobs...)
	if len(m.jobs) > maxJobsKept {
		m.jobs = m.jobs[:maxJobsKept]
	}
	m.jobsMu.Unlock()
	m.emit(job)

	go m.runJob(id, commands)
	return job
}

func (m *Manager) runJob(id string, commands [][]string) {
	m.opMu.Lock()
	defer m.opMu.Unlock()

	var logBuf bytes.Buffer
	appendLog := func(chunk string) {
		if chunk == "" {
			return
		}
		if logBuf.Len()+len(chunk) > maxLogBytes {
			keep := maxLogBytes - len(chunk)
			if keep < 0 {
				chunk = chunk[len(chunk)-maxLogBytes:]
				logBuf.Reset()
			} else {
				existing := logBuf.String()
				logBuf.Reset()
				logBuf.WriteString(existing[len(existing)-keep:])
			}
		}
		logBuf.WriteString(chunk)
		m.updateJob(id, func(j *Job) {
			j.Log = logBuf.String()
		})
	}

	for _, args := range commands {
		appendLog("$ mise " + strings.Join(args, " ") + "\n")
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Minute)
		cmd := exec.CommandContext(ctx, m.bin, args...)
		cmd.Env = m.miseEnv()
		pr, pw := io.Pipe()
		cmd.Stdout = pw
		cmd.Stderr = pw

		if err := cmd.Start(); err != nil {
			cancel()
			_ = pw.Close()
			_ = pr.Close()
			now := time.Now().UTC()
			appendLog("error: " + err.Error() + "\n")
			m.updateJob(id, func(j *Job) {
				j.Status = "failed"
				j.Error = err.Error()
				j.FinishedAt = &now
			})
			return
		}

		var readerWG sync.WaitGroup
		readerWG.Add(1)
		go func() {
			defer readerWG.Done()
			br := bufio.NewReaderSize(pr, 8192)
			for {
				line, err := br.ReadString('\n')
				if line != "" {
					appendLog(line)
				}
				if err != nil {
					return
				}
			}
		}()

		err := cmd.Wait()
		_ = pw.Close()
		readerWG.Wait()
		_ = pr.Close()
		cancel()

		if err != nil {
			now := time.Now().UTC()
			m.updateJob(id, func(j *Job) {
				j.Status = "failed"
				j.Error = err.Error()
				j.FinishedAt = &now
			})
			return
		}
	}

	now := time.Now().UTC()
	m.updateJob(id, func(j *Job) {
		j.Status = "succeeded"
		j.FinishedAt = &now
	})
}

func (m *Manager) updateJob(id string, fn func(j *Job)) {
	m.jobsMu.Lock()
	var updated *Job
	for i := range m.jobs {
		if m.jobs[i].ID == id {
			fn(&m.jobs[i])
			cp := m.jobs[i]
			updated = &cp
			break
		}
	}
	m.jobsMu.Unlock()
	if updated != nil {
		m.emit(*updated)
	}
}

func (m *Manager) emit(j Job) {
	if m.OnJobUpdate != nil {
		m.OnJobUpdate(j)
	}
}
