package acp

import (
	"bufio"
	"context"
	"encoding/json"
	"io"
	"strings"
	"testing"
	"time"
)

func TestClientFramingPermissionsAndLargeLine(t *testing.T) {
	clientToSrvR, clientToSrvW := io.Pipe()
	srvToClientR, srvToClientW := io.Pipe()

	client := NewStreamClient(clientToSrvW, srvToClientR, nil)
	defer func() { _ = client.Stop() }()

	largeText := strings.Repeat("A", 140*1024)
	updateCh := make(chan string, 4)
	permCh := make(chan PendingPermission, 1)

	client.OnSessionUpdate = func(sessionID string, update json.RawMessage) {
		updateCh <- sessionID + ":" + string(update)
	}
	client.OnPermissionRequest = func(req PendingPermission) {
		permCh <- req
	}

	// Fake agy acp server goroutine
	serverErr := make(chan error, 1)
	go func() {
		defer close(serverErr)
		br := bufio.NewReader(clientToSrvR)
		write := func(v any) error {
			b, err := json.Marshal(v)
			if err != nil {
				return err
			}
			_, err = srvToClientW.Write(append(b, '\n'))
			return err
		}

		// 1. Read session/set_config_option (integer id)
		line, err := br.ReadBytes('\n')
		if err != nil {
			serverErr <- err
			return
		}
		var req JSONRPCMessage
		if err := json.Unmarshal(line, &req); err != nil {
			serverErr <- err
			return
		}
		if req.Method != "session/set_config_option" || string(req.ID) != "1" {
			t.Errorf("unexpected first request: method=%s id=%s", req.Method, string(req.ID))
		}
		if err := write(map[string]any{
			"jsonrpc": "2.0",
			"id":      1,
			"result": map[string]any{
				"configOptions": []map[string]any{
					{"id": "model", "name": "Model", "category": "model", "type": "select", "currentValue": "gemini-4-neon", "options": []any{}},
				},
			},
		}); err != nil {
			serverErr <- err
			return
		}

		// 2. Emit large (>128KB) session/update notification
		if err := write(map[string]any{
			"jsonrpc": "2.0",
			"method":  "session/update",
			"params": map[string]any{
				"sessionId": "s1",
				"update": map[string]any{
					"sessionUpdate": "agent_message_chunk",
					"content":       map[string]any{"type": "text", "text": largeText},
				},
			},
		}); err != nil {
			serverErr <- err
			return
		}

		// 3. Emit reverse session/request_permission with STRING id "1"
		if err := write(map[string]any{
			"jsonrpc": "2.0",
			"id":      "1",
			"method":  "session/request_permission",
			"params": map[string]any{
				"sessionId": "s1",
				"toolCall":  map[string]any{"toolCallId": "tc1", "title": "echo hi"},
				"options": []map[string]any{
					{"optionId": "allow", "name": "Allow", "kind": "allow_once"},
					{"optionId": "deny", "name": "Deny", "kind": "reject_once"},
				},
			},
		}); err != nil {
			serverErr <- err
			return
		}

		// 4. Verify client preserves exact raw string id "1" on reply
		permRespLine, err := br.ReadBytes('\n')
		if err != nil {
			serverErr <- err
			return
		}
		var permResp JSONRPCMessage
		if err := json.Unmarshal(permRespLine, &permResp); err != nil {
			serverErr <- err
			return
		}
		if string(permResp.ID) != `"1"` {
			t.Errorf("expected raw string id \"1\", got %s", string(permResp.ID))
		}

		// 5. Read session/cancel notification (no id)
		cancelLine, err := br.ReadBytes('\n')
		if err != nil {
			serverErr <- err
			return
		}
		var cancelMsg JSONRPCMessage
		if err := json.Unmarshal(cancelLine, &cancelMsg); err != nil {
			serverErr <- err
			return
		}
		if cancelMsg.Method != "session/cancel" || len(cancelMsg.ID) != 0 {
			t.Errorf("expected session/cancel notification, got method=%s id=%s", cancelMsg.Method, string(cancelMsg.ID))
		}
	}()

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	opts, err := client.SetConfigOption(ctx, "s1", "model", "gemini-4-neon")
	if err != nil {
		t.Fatalf("SetConfigOption failed: %v", err)
	}
	if len(opts) != 1 || opts[0].CurrentValue != "gemini-4-neon" {
		t.Fatalf("unexpected configOptions: %+v", opts)
	}

	select {
	case got := <-updateCh:
		if len(got) < 140*1024 {
			t.Fatalf("expected large update >140KB, got %d bytes", len(got))
		}
	case <-ctx.Done():
		t.Fatal("timed out waiting for large session/update")
	}

	select {
	case req := <-permCh:
		if req.RequestID != "1" || string(req.RawID) != `"1"` {
			t.Fatalf("unexpected permission id: reqID=%s raw=%s", req.RequestID, string(req.RawID))
		}
		if err := client.RespondPermission(req.RawID, "allow", false); err != nil {
			t.Fatalf("RespondPermission failed: %v", err)
		}
	case <-ctx.Done():
		t.Fatal("timed out waiting for permission request")
	}

	if err := client.Cancel("s1"); err != nil {
		t.Fatalf("Cancel failed: %v", err)
	}

	select {
	case err := <-serverErr:
		if err != nil {
			t.Fatalf("server error: %v", err)
		}
	case <-ctx.Done():
		t.Fatal("timed out waiting for server goroutine")
	}
}
