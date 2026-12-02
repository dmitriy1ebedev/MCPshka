package codexdaemon

import (
	"context"
	"fmt"
	"net"
	"net/http"
	"path/filepath"
	"testing"
	"time"

	"github.com/gorilla/websocket"
)

func TestDaemonRPC(t *testing.T) {
	listener, err := net.Listen("unix", filepath.Join(t.TempDir(), "daemon.sock"))
	if err != nil {
		t.Fatal(err)
	}
	received := make(chan error, 1)
	server := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		received <- serveTestDaemon(w, r)
	})}
	go server.Serve(listener)
	t.Cleanup(func() { server.Close() })
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	conn, err := dialDaemon(ctx, listener.Addr().String(), object{"name": "test"}, false)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.conn.Close()
	reply, err := conn.call("thread/read", object{"threadId": "session-123"})
	if err != nil || field(reply, "id") != "session-123" {
		t.Fatal(reply, err)
	}
	if err := <-received; err != nil {
		t.Fatal(err)
	}
}

func serveTestDaemon(w http.ResponseWriter, r *http.Request) error {
	upgrader := websocket.Upgrader{}
	ws, err := upgrader.Upgrade(w, r, nil)
	if err != nil {
		return err
	}
	defer ws.Close()
	for i, method := range []string{"initialize", "initialized", "thread/read"} {
		var msg object
		if err := ws.ReadJSON(&msg); err != nil {
			return err
		}
		if field(msg, "method") != method {
			return fmt.Errorf("expected %s", method)
		}
		if i == 1 {
			if _, ok := msg["id"]; ok {
				return fmt.Errorf("initialized must be a notification")
			}
			continue
		}
		if i == 0 && obj(obj(msg["params"])["capabilities"])["experimentalApi"] != true {
			return fmt.Errorf("missing experimental capabilities")
		}
		if err := ws.WriteJSON(object{"method": "unrelated/event"}); err != nil {
			return err
		}
		if err := ws.WriteJSON(object{"id": msg["id"], "result": object{"id": "session-123"}}); err != nil {
			return err
		}
	}
	return nil
}
