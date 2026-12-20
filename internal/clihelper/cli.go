package clihelper

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os/exec"
	"regexp"
	"strings"
	"sync"
	"time"
)

var urlPattern = regexp.MustCompile(`https://[^\s"'<>]+`)

// Helper wraps official non-ACP `agy` CLI subcommands (`login`, `usage`).
type Helper struct {
	agyBin string

	usageMu   sync.Mutex
	usageData json.RawMessage
	usageAt   time.Time

	loginMu      sync.Mutex
	loginCmd     *exec.Cmd
	loginStdin   io.WriteCloser
	loginURL     string
	loginStatus  string // "idle" | "waiting_code" | "done" | "failed"
	loginMessage string
}

func New(agyBin string) *Helper {
	if strings.TrimSpace(agyBin) == "" {
		agyBin = "agy"
	}
	return &Helper{
		agyBin:      agyBin,
		loginStatus: "idle",
	}
}

// AuthStatus executes `agy login --status` (exit 0 = signed in).
func (h *Helper) AuthStatus(ctx context.Context) bool {
	cctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	cmd := exec.CommandContext(cctx, h.agyBin, "login", "--status")
	return cmd.Run() == nil
}

// LoginState summarizes the headless `agy login --no-browser` flow.
type LoginState struct {
	Status  string `json:"status"`
	URL     string `json:"url,omitempty"`
	Message string `json:"message,omitempty"`
}

func (h *Helper) GetLoginState() LoginState {
	h.loginMu.Lock()
	defer h.loginMu.Unlock()
	return LoginState{
		Status:  h.loginStatus,
		URL:     h.loginURL,
		Message: h.loginMessage,
	}
}

// StartHeadlessLogin launches `agy login --no-browser` and waits briefly for the printed sign-in URL.
func (h *Helper) StartHeadlessLogin(ctx context.Context) (LoginState, error) {
	h.loginMu.Lock()
	if h.loginCmd != nil && h.loginCmd.Process != nil {
		_ = h.loginCmd.Process.Kill()
		h.loginCmd = nil
		h.loginStdin = nil
	}
	h.loginStatus = "starting"
	h.loginURL = ""
	h.loginMessage = ""
	h.loginMu.Unlock()

	cmd := exec.Command(h.agyBin, "login", "--no-browser")
	stdin, err := cmd.StdinPipe()
	if err != nil {
		return h.failLogin(err.Error()), err
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		_ = stdin.Close()
		return h.failLogin(err.Error()), err
	}
	stderr, err := cmd.StderrPipe()
	if err != nil {
		_ = stdin.Close()
		_ = stdout.Close()
		return h.failLogin(err.Error()), err
	}
	if err := cmd.Start(); err != nil {
		return h.failLogin(err.Error()), err
	}

	h.loginMu.Lock()
	h.loginCmd = cmd
	h.loginStdin = stdin
	h.loginStatus = "waiting_code"
	h.loginMu.Unlock()

	urlCh := make(chan string, 1)
	var outBuf bytes.Buffer
	var bufMu sync.Mutex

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
				if match := urlPattern.FindString(s); match != "" {
					h.loginMu.Lock()
					if h.loginURL == "" {
						h.loginURL = match
						select {
						case urlCh <- match:
						default:
						}
					}
					h.loginMu.Unlock()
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
		h.loginMu.Lock()
		defer h.loginMu.Unlock()
		if h.loginCmd != cmd {
			return
		}
		h.loginCmd = nil
		h.loginStdin = nil
		if err == nil {
			h.loginStatus = "done"
			h.loginMessage = "Signed in successfully"
		} else {
			bufMu.Lock()
			msg := strings.TrimSpace(outBuf.String())
			bufMu.Unlock()
			h.loginStatus = "failed"
			if msg == "" {
				msg = err.Error()
			}
			h.loginMessage = msg
		}
	}()

	waitCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	select {
	case <-urlCh:
	case <-waitCtx.Done():
	}
	return h.GetLoginState(), nil
}

func (h *Helper) failLogin(msg string) LoginState {
	h.loginMu.Lock()
	defer h.loginMu.Unlock()
	h.loginStatus = "failed"
	h.loginMessage = msg
	return LoginState{Status: h.loginStatus, Message: msg}
}

// SubmitLoginCode writes the authorization code to the running `agy login --no-browser` process.
func (h *Helper) SubmitLoginCode(ctx context.Context, code string) (LoginState, error) {
	code = strings.TrimSpace(code)
	if code == "" {
		return h.GetLoginState(), errors.New("authorization code is required")
	}
	h.loginMu.Lock()
	stdin := h.loginStdin
	cmd := h.loginCmd
	h.loginMu.Unlock()
	if stdin == nil || cmd == nil {
		return h.GetLoginState(), errors.New("no active headless login session")
	}
	if _, err := io.WriteString(stdin, code+"\n"); err != nil {
		return h.GetLoginState(), fmt.Errorf("submit code: %w", err)
	}
	_ = stdin.Close()

	// Poll briefly for completion
	deadline := time.NewTimer(15 * time.Second)
	defer deadline.Stop()
	ticker := time.NewTicker(250 * time.Millisecond)
	defer ticker.Stop()
	for {
		st := h.GetLoginState()
		if st.Status == "done" || st.Status == "failed" {
			return st, nil
		}
		select {
		case <-ctx.Done():
			return st, ctx.Err()
		case <-deadline.C:
			return st, nil
		case <-ticker.C:
		}
	}
}

// Usage executes `agy usage --json` with a 60s in-memory cache.
func (h *Helper) Usage(ctx context.Context, forceRefresh bool) (json.RawMessage, error) {
	h.usageMu.Lock()
	if !forceRefresh && len(h.usageData) > 0 && time.Since(h.usageAt) < 60*time.Second {
		cp := append(json.RawMessage(nil), h.usageData...)
		h.usageMu.Unlock()
		return cp, nil
	}
	h.usageMu.Unlock()

	cctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	out, err := exec.CommandContext(cctx, h.agyBin, "usage", "--json").Output()
	if err != nil {
		return nil, fmt.Errorf("agy usage failed: %w", err)
	}
	trimmed := bytes.TrimSpace(out)
	if !json.Valid(trimmed) {
		return nil, errors.New("agy usage returned invalid json")
	}

	h.usageMu.Lock()
	h.usageData = append(json.RawMessage(nil), trimmed...)
	h.usageAt = time.Now()
	h.usageMu.Unlock()
	return trimmed, nil
}
