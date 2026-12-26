// Package ipc is how envark talks to envarkd on the same computer: a Unix
// socket in the user's private runtime directory on Linux and macOS, a
// named pipe only the user can open on Windows. Each connection carries one
// request and one response, each a single line of JSON.
package ipc

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net"
	"time"

	"github.com/FooFishes/EnvArk/internal/i18n"
)

// Operations.
const (
	OpStatus = "status"
	OpLink   = "link"
	OpUnlink = "unlink"
	OpSync   = "sync"
)

// Error codes envark turns into messages.
const (
	CodeDevModeRequired = "dev_mode_required"
	CodeNotLoggedIn     = "not_logged_in"
	CodeNotLinked       = "not_linked"
	CodeBadRequest      = "bad_request"
	CodeFailed          = "failed"
)

// Request asks envarkd to do something.
type Request struct {
	Op string `json:"op"`
	// Dir is the project directory, for link, unlink and sync.
	Dir string `json:"dir,omitempty"`
	// Lang is the language of the terminal, which the answer is worded in.
	Lang string `json:"lang,omitempty"`
}

// Response is envarkd's answer.
type Response struct {
	OK     bool         `json:"ok"`
	Code   string       `json:"code,omitempty"`
	Error  string       `json:"error,omitempty"`
	Daemon *DaemonInfo  `json:"daemon,omitempty"`
	Links  []LinkStatus `json:"links,omitempty"`
}

// DaemonInfo describes the running envarkd.
type DaemonInfo struct {
	Version string `json:"version"`
	PID     int    `json:"pid"`
	// Store is where secret files are kept.
	Store string `json:"store"`
	// Locked is true while the files are wiped because the session is locked.
	Locked bool `json:"locked,omitempty"`
}

// LinkStatus is one linked project directory.
type LinkStatus struct {
	Dir         string `json:"dir"`
	Server      string `json:"server"`
	Org         string `json:"org"`
	Project     string `json:"project"`
	Environment string `json:"environment"`
	Folder      string `json:"folder"`
	// EnvFile is the .env link in the project directory; Target is the
	// file it points to.
	EnvFile string `json:"env_file"`
	Target  string `json:"target"`
	// SecretsDir is the directory of one file per key, linked to
	// SecretsTarget; empty when the binding names none.
	SecretsDir    string `json:"secrets_dir,omitempty"`
	SecretsTarget string `json:"secrets_target,omitempty"`
	// Credentials says what envarkd signs in with, e.g. command-line login or AppRole.
	Credentials string     `json:"credentials,omitempty"`
	Keys        int        `json:"keys"`
	SyncedAt    *time.Time `json:"synced_at,omitempty"`
	// Live is true while the change stream for the project is connected.
	Live  bool   `json:"live"`
	Error string `json:"error,omitempty"`
	// Notices are what the developer should know about the files written,
	// such as a certificate written without its private key.
	Notices []string `json:"notices,omitempty"`
}

// MaxMessage bounds one request or response.
const MaxMessage = 1 << 20

// ErrNotRunning means no envarkd answers on this computer.
var ErrNotRunning = i18n.NewError("envarkd is not running", "envarkd 没有运行")

// Encode writes v as one line of JSON.
func Encode(w io.Writer, v any) error {
	data, err := json.Marshal(v)
	if err != nil {
		return err
	}
	if len(data) >= MaxMessage {
		return errors.New("message too large")
	}
	_, err = w.Write(append(data, '\n'))
	return err
}

// Decode reads one line of JSON into v.
func Decode(r *bufio.Reader, v any) error {
	var line []byte
	for {
		chunk, isPrefix, err := r.ReadLine()
		if err != nil {
			return err
		}
		line = append(line, chunk...)
		if len(line) >= MaxMessage {
			return errors.New("message too large")
		}
		if !isPrefix {
			break
		}
	}
	dec := json.NewDecoder(bytes.NewReader(line))
	dec.DisallowUnknownFields()
	return dec.Decode(v)
}

// Call sends one request to envarkd and waits for the answer.
func Call(ctx context.Context, req Request) (*Response, error) {
	if req.Lang == "" {
		req.Lang = string(i18n.Current())
	}
	conn, err := dial(ctx)
	if err != nil {
		return nil, err
	}
	defer conn.Close()
	if dl, ok := ctx.Deadline(); ok {
		_ = conn.SetDeadline(dl)
	}
	if err := Encode(conn, req); err != nil {
		return nil, err
	}
	var res Response
	if err := Decode(bufio.NewReader(conn), &res); err != nil {
		return nil, i18n.Errorf("can't read the answer of envarkd: %w", "无法读取 envarkd 的回应：%w", err)
	}
	return &res, nil
}

// Handler answers a request.
type Handler func(context.Context, Request) Response

// Serve answers connections until the listener is closed.
func Serve(ctx context.Context, ln net.Listener, h Handler) error {
	for {
		conn, err := ln.Accept()
		if err != nil {
			if errors.Is(err, net.ErrClosed) || ctx.Err() != nil {
				return nil
			}
			return err
		}
		go handle(ctx, conn, h)
	}
}

// handleTimeout bounds one exchange; a link reads values from the server.
const handleTimeout = 2 * time.Minute

func handle(ctx context.Context, conn net.Conn, h Handler) {
	defer conn.Close()
	_ = conn.SetDeadline(time.Now().Add(handleTimeout))
	var req Request
	if err := Decode(bufio.NewReader(conn), &req); err != nil {
		_ = Encode(conn, Response{Code: CodeBadRequest, Error: err.Error()})
		return
	}
	ctx, cancel := context.WithTimeout(ctx, handleTimeout)
	defer cancel()
	_ = Encode(conn, h(ctx, req))
}
