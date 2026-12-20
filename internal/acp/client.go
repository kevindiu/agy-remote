package acp

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os/exec"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

var (
	ErrClosed      = errors.New("acp client closed")
	ErrNotStarted  = errors.New("acp client not started")
	ErrUnavailable = errors.New("acp subprocess unavailable")
)

// Client manages a single `agy acp` stdio JSON-RPC 2.0 connection.
type Client struct {
	bin               string
	args              []string
	logger            *slog.Logger
	processPerSession bool

	OnSessionUpdate     func(sessionID string, update json.RawMessage)
	OnPermissionRequest func(req PendingPermission)
	OnStateChange       func(running bool, info *InitializeResult)

	mu            sync.Mutex
	cmd           *exec.Cmd
	stdin         io.WriteCloser
	stdout        io.ReadCloser
	writeMu       sync.Mutex
	nextID        atomic.Int64
	pending       map[string]chan JSONRPCMessage
	running       bool
	closing       bool
	initResult    *InitializeResult
	restartCancel context.CancelFunc
	doneCh        chan struct{}
}

// NewClient constructs an ACP client targeting bin (e.g. "agy").
func NewClient(bin string, processPerSession bool, logger *slog.Logger) *Client {
	args := []string{"acp"}
	if processPerSession {
		args = append(args, "--process-per-session")
	}
	if logger == nil {
		logger = slog.Default()
	}
	return &Client{
		bin:               bin,
		args:              args,
		logger:            logger,
		processPerSession: processPerSession,
		pending:           make(map[string]chan JSONRPCMessage),
	}
}

// NewStreamClient creates a Client wired directly to caller-supplied streams (used in tests).
func NewStreamClient(stdin io.WriteCloser, stdout io.ReadCloser, logger *slog.Logger) *Client {
	if logger == nil {
		logger = slog.Default()
	}
	c := &Client{
		logger:  logger,
		stdin:   stdin,
		stdout:  stdout,
		pending: make(map[string]chan JSONRPCMessage),
		running: true,
		doneCh:  make(chan struct{}),
	}
	go c.readLoop(stdout, c.doneCh)
	return c
}

// Start launches the `agy acp` subprocess and completes the ACP initialize handshake.
func (c *Client) Start(ctx context.Context) error {
	c.mu.Lock()
	if c.running {
		c.mu.Unlock()
		return nil
	}
	c.closing = false
	runCtx, cancel := context.WithCancel(context.Background())
	c.restartCancel = cancel
	c.mu.Unlock()

	if err := c.spawn(ctx); err != nil {
		go c.supervise(runCtx)
		return err
	}
	go c.supervise(runCtx)
	return nil
}

func (c *Client) supervise(ctx context.Context) {
	backoff := time.Second
	for {
		c.mu.Lock()
		done := c.doneCh
		closing := c.closing
		c.mu.Unlock()
		if closing {
			return
		}
		if done != nil {
			select {
			case <-ctx.Done():
				return
			case <-done:
			}
			backoff = time.Second
		}

		c.mu.Lock()
		if c.closing {
			c.mu.Unlock()
			return
		}
		c.mu.Unlock()

		select {
		case <-ctx.Done():
			return
		case <-time.After(backoff):
		}

		attemptCtx, cancel := context.WithTimeout(ctx, 20*time.Second)
		err := c.spawn(attemptCtx)
		cancel()
		if err != nil {
			c.logger.Warn("acp respawn failed", "err", err, "backoff", backoff)
			if backoff < 30*time.Second {
				backoff *= 2
			}
			continue
		}
		c.logger.Info("acp subprocess restarted")
		backoff = time.Second
	}
}

func (c *Client) spawn(ctx context.Context) error {
	cmd := exec.Command(c.bin, c.args...)
	stdin, err := cmd.StdinPipe()
	if err != nil {
		return fmt.Errorf("acp stdin pipe: %w", err)
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		_ = stdin.Close()
		return fmt.Errorf("acp stdout pipe: %w", err)
	}
	stderr, err := cmd.StderrPipe()
	if err != nil {
		_ = stdin.Close()
		_ = stdout.Close()
		return fmt.Errorf("acp stderr pipe: %w", err)
	}

	if err := cmd.Start(); err != nil {
		return fmt.Errorf("start %s %v: %w", c.bin, c.args, err)
	}

	doneCh := make(chan struct{})
	c.mu.Lock()
	c.cmd = cmd
	c.stdin = stdin
	c.stdout = stdout
	c.doneCh = doneCh
	c.running = true
	c.mu.Unlock()

	go c.logStderr(stderr)
	go c.readLoop(stdout, doneCh)
	go func() {
		waitErr := cmd.Wait()
		if waitErr != nil {
			c.logger.Warn("acp process exited", "err", waitErr)
		}
		c.handleDisconnect(doneCh)
	}()

	initRes, err := c.Initialize(ctx)
	if err != nil {
		c.logger.Warn("acp initialize failed", "err", err)
		_ = cmd.Process.Kill()
		return fmt.Errorf("acp initialize: %w", err)
	}

	c.mu.Lock()
	c.initResult = &initRes
	cb := c.OnStateChange
	c.mu.Unlock()
	if cb != nil {
		cb(true, &initRes)
	}
	c.logger.Info("acp initialized", "agent", initRes.AgentInfo.Name, "version", initRes.AgentInfo.Version)
	return nil
}

func (c *Client) handleDisconnect(doneCh chan struct{}) {
	c.mu.Lock()
	if c.doneCh != doneCh {
		c.mu.Unlock()
		return
	}
	c.running = false
	c.initResult = nil
	pending := c.pending
	c.pending = make(map[string]chan JSONRPCMessage)
	cb := c.OnStateChange
	c.mu.Unlock()

	for _, ch := range pending {
		close(ch)
	}
	select {
	case <-doneCh:
	default:
		close(doneCh)
	}
	if cb != nil {
		cb(false, nil)
	}
}

func (c *Client) logStderr(r io.Reader) {
	br := bufio.NewReaderSize(r, 16*1024)
	for {
		line, err := br.ReadBytes('\n')
		if len(line) > 0 {
			c.logger.Debug("acp stderr", "line", strings.TrimSpace(string(line)))
		}
		if err != nil {
			return
		}
	}
}

// readLoop reads NDJSON messages without bufio.Scanner's 64KB line limit.
func (c *Client) readLoop(r io.Reader, doneCh chan struct{}) {
	br := bufio.NewReaderSize(r, 64*1024)
	for {
		line, err := br.ReadBytes('\n')
		if len(line) > 0 {
			trimmed := bytes.TrimSpace(line)
			if len(trimmed) > 0 {
				var msg JSONRPCMessage
				if uerr := json.Unmarshal(trimmed, &msg); uerr != nil {
					c.logger.Warn("acp invalid json line", "err", uerr, "len", len(trimmed))
				} else {
					c.dispatch(msg)
				}
			}
		}
		if err != nil {
			if !errors.Is(err, io.EOF) {
				c.logger.Debug("acp stdout read ended", "err", err)
			}
			c.handleDisconnect(doneCh)
			return
		}
	}
}

func normalizeID(raw json.RawMessage) string {
	s := strings.TrimSpace(string(raw))
	if s == "" || s == "null" {
		return ""
	}
	return s
}

func (c *Client) dispatch(msg JSONRPCMessage) {
	hasMethod := msg.Method != ""
	hasID := len(bytes.TrimSpace(msg.ID)) > 0 && string(bytes.TrimSpace(msg.ID)) != "null"

	// Response to a client->server request.
	if !hasMethod && hasID {
		key := normalizeID(msg.ID)
		c.mu.Lock()
		ch, ok := c.pending[key]
		if ok {
			delete(c.pending, key)
		}
		c.mu.Unlock()
		if ok {
			ch <- msg
			close(ch)
		}
		return
	}

	// Server->client notification.
	if hasMethod && !hasID {
		if msg.Method == "session/update" && c.OnSessionUpdate != nil {
			var params SessionUpdateParams
			if err := json.Unmarshal(msg.Params, &params); err != nil {
				c.logger.Warn("acp bad session/update", "err", err)
				return
			}
			c.OnSessionUpdate(params.SessionID, params.Update)
		}
		return
	}

	// Server->client reverse request (e.g. session/request_permission).
	if hasMethod && hasID {
		if msg.Method == "session/request_permission" {
			var params PermissionRequestParams
			if err := json.Unmarshal(msg.Params, &params); err != nil {
				c.logger.Warn("acp bad permission request", "err", err)
				_ = c.writeError(msg.ID, -32602, "invalid permission params")
				return
			}
			reqID := strings.Trim(string(bytes.TrimSpace(msg.ID)), `"`)
			if c.OnPermissionRequest != nil {
				rawCopy := append(json.RawMessage(nil), msg.ID...)
				c.OnPermissionRequest(PendingPermission{
					RawID:     rawCopy,
					RequestID: reqID,
					SessionID: params.SessionID,
					ToolCall:  params.ToolCall,
					Options:   params.Options,
				})
				return
			}
			// No handler attached: cancel safely.
			_ = c.RespondPermission(msg.ID, "", true)
			return
		}
		_ = c.writeError(msg.ID, -32601, "method not supported: "+msg.Method)
	}
}

func (c *Client) writeJSON(v any) error {
	data, err := json.Marshal(v)
	if err != nil {
		return err
	}
	data = append(data, '\n')

	c.mu.Lock()
	stdin := c.stdin
	running := c.running
	c.mu.Unlock()
	if !running || stdin == nil {
		return ErrUnavailable
	}

	c.writeMu.Lock()
	defer c.writeMu.Unlock()
	_, err = stdin.Write(data)
	return err
}

func (c *Client) writeError(rawID json.RawMessage, code int, message string) error {
	return c.writeJSON(JSONRPCMessage{
		JSONRPC: "2.0",
		ID:      rawID,
		Error:   &RPCError{Code: code, Message: message},
	})
}

func (c *Client) call(ctx context.Context, method string, params any, out any) error {
	idNum := c.nextID.Add(1)
	rawID := json.RawMessage(strconv.FormatInt(idNum, 10))
	key := string(rawID)

	var rawParams json.RawMessage
	if params != nil {
		b, err := json.Marshal(params)
		if err != nil {
			return err
		}
		rawParams = b
	}

	ch := make(chan JSONRPCMessage, 1)
	c.mu.Lock()
	if !c.running {
		c.mu.Unlock()
		return ErrUnavailable
	}
	c.pending[key] = ch
	c.mu.Unlock()

	if err := c.writeJSON(JSONRPCMessage{
		JSONRPC: "2.0",
		ID:      rawID,
		Method:  method,
		Params:  rawParams,
	}); err != nil {
		c.mu.Lock()
		delete(c.pending, key)
		c.mu.Unlock()
		return err
	}

	select {
	case <-ctx.Done():
		c.mu.Lock()
		delete(c.pending, key)
		c.mu.Unlock()
		return ctx.Err()
	case resp, ok := <-ch:
		if !ok {
			return ErrUnavailable
		}
		if resp.Error != nil {
			return resp.Error
		}
		if out != nil && len(resp.Result) > 0 {
			if err := json.Unmarshal(resp.Result, out); err != nil {
				return fmt.Errorf("decode %s result: %w", method, err)
			}
		}
		return nil
	}
}

func (c *Client) notify(method string, params any) error {
	var rawParams json.RawMessage
	if params != nil {
		b, err := json.Marshal(params)
		if err != nil {
			return err
		}
		rawParams = b
	}
	return c.writeJSON(JSONRPCMessage{
		JSONRPC: "2.0",
		Method:  method,
		Params:  rawParams,
	})
}

func (c *Client) IsRunning() bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.running
}

func (c *Client) AgentInfo() *InitializeResult {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.initResult == nil {
		return nil
	}
	cp := *c.initResult
	return &cp
}

func (c *Client) Stop() error {
	c.mu.Lock()
	c.closing = true
	cancel := c.restartCancel
	stdin := c.stdin
	cmd := c.cmd
	c.running = false
	pending := c.pending
	c.pending = make(map[string]chan JSONRPCMessage)
	c.mu.Unlock()

	if cancel != nil {
		cancel()
	}
	for _, ch := range pending {
		close(ch)
	}
	if stdin != nil {
		_ = stdin.Close()
	}
	if cmd != nil && cmd.Process != nil {
		_ = cmd.Process.Kill()
	}
	return nil
}

func (c *Client) Initialize(ctx context.Context) (InitializeResult, error) {
	var res InitializeResult
	err := c.call(ctx, "initialize", InitializeParams{
		ProtocolVersion: 1,
		ClientCapabilities: ClientCapabilities{
			FS:       FSCapabilities{ReadTextFile: false, WriteTextFile: false},
			Terminal: false,
		},
		ClientInfo: ClientInfo{
			Name:    "agy-remote",
			Version: "0.1.0",
		},
	}, &res)
	return res, err
}

func (c *Client) ListSessions(ctx context.Context) ([]SessionSummary, error) {
	var res ListSessionsResult
	if err := c.call(ctx, "session/list", map[string]any{}, &res); err != nil {
		return nil, err
	}
	return res.Sessions, nil
}

func (c *Client) NewSession(ctx context.Context, cwd string) (NewSessionResult, error) {
	var res NewSessionResult
	err := c.call(ctx, "session/new", map[string]any{
		"cwd":        cwd,
		"mcpServers": []any{},
	}, &res)
	return res, err
}

// ResumeSession tries session/resume first and falls back to session/load if resume fails.
func (c *Client) ResumeSession(ctx context.Context, sessionID, cwd string) (NewSessionResult, error) {
	var res NewSessionResult
	params := map[string]any{
		"sessionId":  sessionID,
		"cwd":        cwd,
		"mcpServers": []any{},
	}
	err := c.call(ctx, "session/resume", params, &res)
	if err == nil {
		if res.SessionID == "" {
			res.SessionID = sessionID
		}
		return res, nil
	}
	var loadRes NewSessionResult
	if lerr := c.call(ctx, "session/load", params, &loadRes); lerr != nil {
		return res, fmt.Errorf("session/resume: %v; session/load: %w", err, lerr)
	}
	if loadRes.SessionID == "" {
		loadRes.SessionID = sessionID
	}
	return loadRes, nil
}

func (c *Client) ForkSession(ctx context.Context, sessionID, cwd string) (NewSessionResult, error) {
	var res NewSessionResult
	err := c.call(ctx, "session/fork", map[string]any{
		"sessionId":  sessionID,
		"cwd":        cwd,
		"mcpServers": []any{},
	}, &res)
	return res, err
}

func (c *Client) CloseSession(ctx context.Context, sessionID string) error {
	return c.call(ctx, "session/close", map[string]any{
		"sessionId": sessionID,
	}, nil)
}

func (c *Client) SetConfigOption(ctx context.Context, sessionID, configID, value string) ([]ConfigOption, error) {
	var res SetConfigOptionResult
	err := c.call(ctx, "session/set_config_option", map[string]any{
		"sessionId": sessionID,
		"configId":  configID,
		"value":     value,
	}, &res)
	return res.ConfigOptions, err
}

func (c *Client) Prompt(ctx context.Context, sessionID string, parts []PromptPart) (PromptResult, error) {
	var res PromptResult
	err := c.call(ctx, "session/prompt", map[string]any{
		"sessionId": sessionID,
		"prompt":    parts,
	}, &res)
	return res, err
}

func (c *Client) Cancel(sessionID string) error {
	return c.notify("session/cancel", map[string]any{
		"sessionId": sessionID,
	})
}

func (c *Client) RespondPermission(rawID json.RawMessage, optionID string, cancelled bool) error {
	outcome := map[string]any{"outcome": "cancelled"}
	if !cancelled {
		outcome = map[string]any{
			"outcome":  "selected",
			"optionId": optionID,
		}
	}
	return c.writeJSON(struct {
		JSONRPC string          `json:"jsonrpc"`
		ID      json.RawMessage `json:"id"`
		Result  map[string]any  `json:"result"`
	}{
		JSONRPC: "2.0",
		ID:      rawID,
		Result:  map[string]any{"outcome": outcome},
	})
}
