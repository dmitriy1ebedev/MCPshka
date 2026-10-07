package rootbroker

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"strings"
	"syscall"
	"time"
)

const (
	DefaultSocketPath = "/run/mcpshka-broker/broker.sock"
	MaxRequestBytes   = 16 * 1024
	MaxResponseBytes  = 128 * 1024
)

type Request struct {
	Family string   `json:"family"`
	Args   []string `json:"args"`
}

type Response struct {
	OK     bool   `json:"ok"`
	Output []byte `json:"output,omitempty"`
	Error  string `json:"error,omitempty"`
}

type BrokerRunner func(context.Context, Config, string, []string) ([]byte, error)

type Server struct {
	Config        Config
	AllowedUID    uint32
	MaxConcurrent int
	Run           BrokerRunner
}

func (s *Server) Serve(ctx context.Context, ln *net.UnixListener) error {
	if ln == nil {
		return errors.New("nil broker listener")
	}
	if s.Run == nil {
		s.Run = func(ctx context.Context, cfg Config, family string, args []string) ([]byte, error) {
			return Run(ctx, cfg, family, args)
		}
	}
	limit := s.MaxConcurrent
	if limit <= 0 {
		limit = 8
	}
	if limit > 32 {
		limit = 32
	}
	sem := make(chan struct{}, limit)
	for {
		if err := ln.SetDeadline(time.Now().Add(time.Second)); err != nil {
			return err
		}
		conn, err := ln.AcceptUnix()
		if err != nil {
			if ctx.Err() != nil {
				return nil
			}
			if ne, ok := err.(net.Error); ok && ne.Timeout() {
				continue
			}
			return err
		}
		select {
		case sem <- struct{}{}:
			go func() {
				defer func() { <-sem }()
				s.handle(conn)
			}()
		default:
			_ = writeResponse(conn, Response{OK: false, Error: "broker busy"})
			_ = conn.Close()
		}
	}
}

func (s *Server) handle(conn *net.UnixConn) {
	defer conn.Close()
	_ = conn.SetDeadline(time.Now().Add(35 * time.Second))

	uid, err := peerUID(conn)
	if err != nil {
		_ = writeResponse(conn, Response{OK: false, Error: "peer authentication failed"})
		return
	}
	if uid != 0 && uid != s.AllowedUID {
		_ = writeResponse(conn, Response{OK: false, Error: "peer uid not authorized"})
		return
	}

	data, err := io.ReadAll(io.LimitReader(conn, MaxRequestBytes+1))
	if err != nil {
		_ = writeResponse(conn, Response{OK: false, Error: "read request failed"})
		return
	}
	if len(data) == 0 || len(data) > MaxRequestBytes {
		_ = writeResponse(conn, Response{OK: false, Error: "request size invalid"})
		return
	}
	var req Request
	if err := json.Unmarshal(data, &req); err != nil {
		_ = writeResponse(conn, Response{OK: false, Error: "invalid request json"})
		return
	}
	req.Family = strings.TrimSpace(req.Family)
	if len(req.Args) > 32 {
		_ = writeResponse(conn, Response{OK: false, Error: "too many arguments"})
		return
	}
	for _, arg := range req.Args {
		if len(arg) > 4096 || strings.ContainsRune(arg, '\x00') {
			_ = writeResponse(conn, Response{OK: false, Error: "invalid argument"})
			return
		}
	}

	ctx, cancel := context.WithTimeout(context.Background(), commandTimeout)
	defer cancel()
	out, runErr := s.Run(ctx, s.Config, req.Family, req.Args)
	if len(out) > maxOutputBytes {
		out = out[:maxOutputBytes]
		if runErr == nil {
			runErr = errors.New("broker output exceeded limit")
		}
	}
	resp := Response{OK: runErr == nil, Output: out}
	if runErr != nil {
		resp.Error = boundedError(runErr.Error())
	}
	_ = writeResponse(conn, resp)
}

func writeResponse(conn *net.UnixConn, resp Response) error {
	data, err := json.Marshal(resp)
	if err != nil {
		return err
	}
	data = append(data, '\n')
	if len(data) > MaxResponseBytes {
		data, _ = json.Marshal(Response{OK: false, Error: "response size exceeded"})
		data = append(data, '\n')
	}
	_, err = conn.Write(data)
	return err
}

func boundedError(v string) string {
	v = strings.TrimSpace(v)
	if len(v) > 2048 {
		v = v[:2048]
	}
	return v
}

func peerUID(conn *net.UnixConn) (uint32, error) {
	raw, err := conn.SyscallConn()
	if err != nil {
		return 0, err
	}
	var cred *syscall.Ucred
	var sockErr error
	if err := raw.Control(func(fd uintptr) {
		cred, sockErr = syscall.GetsockoptUcred(int(fd), syscall.SOL_SOCKET, syscall.SO_PEERCRED)
	}); err != nil {
		return 0, err
	}
	if sockErr != nil {
		return 0, sockErr
	}
	if cred == nil {
		return 0, fmt.Errorf("missing peer credentials")
	}
	return cred.Uid, nil
}
