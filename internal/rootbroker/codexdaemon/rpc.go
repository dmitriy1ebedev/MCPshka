package codexdaemon

import (
	"context"
	"encoding/json"
	"errors"
	"net"
	"time"

	"github.com/gorilla/websocket"
)

const daemonSocket = "/root/.codex/app-server-control/app-server-control.sock"

type object = map[string]any
type caller func(string, object) (object, error)

type rpc struct {
	conn *websocket.Conn
	ctx  context.Context
	seq  int
}

func open(ctx context.Context, verify bool) (*rpc, error) {
	if verify {
		if err := checkSocket(); err != nil {
			return nil, err
		}
	}
	client := object{"name": "mcpshka", "title": "MCPshka", "version": "0.1.56"}
	if verify {
		client = object{"name": "mcpshka-session", "version": "0.1.139"}
	}
	return dialDaemon(ctx, daemonSocket, client, verify)
}

func dialDaemon(ctx context.Context, socket string, client object, verify bool) (*rpc, error) {
	dialer := websocket.Dialer{
		HandshakeTimeout: 5 * time.Second,
		NetDialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
			var dial net.Dialer
			conn, err := dial.DialContext(ctx, "unix", socket)
			if err == nil && verify {
				err = checkPeer(conn.(*net.UnixConn))
				if err != nil {
					conn.Close()
					return nil, err
				}
			}
			return conn, err
		},
	}
	conn, response, err := dialer.DialContext(ctx, "ws://localhost/", nil)
	if err != nil {
		if response != nil {
			response.Body.Close()
		}
		return nil, err
	}
	conn.SetReadLimit(2 * 1024 * 1024)
	r := &rpc{conn: conn, ctx: ctx}
	if _, err = r.call("initialize", object{"clientInfo": client, "capabilities": object{"experimentalApi": true}}); err == nil {
		err = conn.WriteJSON(object{"method": "initialized", "params": object{}})
	}
	if err != nil {
		conn.Close()
		return nil, err
	}
	return r, nil
}

func (r *rpc) call(method string, params object) (object, error) {
	r.seq++
	deadline := time.Now().Add(8 * time.Second)
	if d, ok := r.ctx.Deadline(); ok && d.Before(deadline) {
		deadline = d
	}
	stop := context.AfterFunc(r.ctx, func() { r.conn.UnderlyingConn().Close() })
	defer stop()
	r.conn.SetWriteDeadline(deadline)
	r.conn.SetReadDeadline(deadline)
	if err := r.conn.WriteJSON(object{"id": r.seq, "method": method, "params": params}); err != nil {
		return nil, err
	}
	for range 128 {
		_, raw, err := r.conn.ReadMessage()
		if err != nil {
			return nil, err
		}
		var response struct {
			ID     json.RawMessage
			Result object
			Error  json.RawMessage
		}
		if err := json.Unmarshal(raw, &response); err != nil {
			return nil, err
		}
		var id int
		if json.Unmarshal(response.ID, &id) == nil && id == r.seq {
			if response.Error != nil || response.Result == nil {
				return nil, errors.New("daemon RPC rejected")
			}
			return response.Result, nil
		}
	}
	return nil, errors.New("daemon notification budget exceeded")
}
