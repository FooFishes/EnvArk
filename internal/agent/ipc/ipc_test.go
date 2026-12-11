package ipc

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

func TestEncodeDecodeRoundTrip(t *testing.T) {
	at := time.Date(2026, 12, 11, 8, 0, 0, 0, time.UTC)
	in := Response{
		OK:     true,
		Daemon: &DaemonInfo{Version: "1.0", PID: 42, Store: "/run/user/1000/envark/secrets"},
		Links: []LinkStatus{{
			Dir: "/home/me/web", Server: "https://e.example", Org: "acme", Project: "web", Environment: "dev",
			Folder: "/", EnvFile: "/home/me/web/.env", Target: "/run/user/1000/envark/secrets/ab/.env",
			Keys: 3, SyncedAt: &at, Live: true,
		}},
	}
	var buf bytes.Buffer
	if err := Encode(&buf, in); err != nil {
		t.Fatal(err)
	}
	if n := bytes.Count(buf.Bytes(), []byte("\n")); n != 1 || !bytes.HasSuffix(buf.Bytes(), []byte("\n")) {
		t.Fatalf("not one line: %q", buf.String())
	}
	var out Response
	if err := Decode(bufio.NewReader(&buf), &out); err != nil {
		t.Fatal(err)
	}
	if !out.OK || out.Daemon.PID != 42 || len(out.Links) != 1 || !out.Links[0].SyncedAt.Equal(at) || !out.Links[0].Live {
		t.Fatalf("decoded %+v", out)
	}
}

func TestDecodeRejects(t *testing.T) {
	var r Request
	if err := Decode(bufio.NewReader(strings.NewReader(`{"op":"link","token":"x"}`+"\n")), &r); err == nil {
		t.Error("unknown field accepted")
	}
	huge := `{"op":"` + strings.Repeat("a", MaxMessage) + `"}` + "\n"
	if err := Decode(bufio.NewReaderSize(strings.NewReader(huge), 4096), &r); err == nil {
		t.Error("oversized message accepted")
	}
	if err := Encode(&bytes.Buffer{}, Request{Op: strings.Repeat("a", MaxMessage)}); err == nil {
		t.Error("oversized message written")
	}
}

func testAddress(t *testing.T) string {
	if runtime.GOOS == "windows" {
		return fmt.Sprintf(`\\.\pipe\envarkd-test-%d`, time.Now().UnixNano())
	}
	// Unix socket paths are short; t.TempDir can be too long on macOS.
	return filepath.Join(t.TempDir(), "d.sock")
}

func TestServeAndCall(t *testing.T) {
	addr := testAddress(t)
	ln, err := listenAt(addr)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan error, 1)
	go func() {
		done <- Serve(ctx, ln, func(_ context.Context, req Request) Response {
			if req.Op != OpLink || req.Dir != "/home/me/web" {
				return Response{Code: CodeBadRequest, Error: "unexpected " + req.Op}
			}
			return Response{OK: true, Links: []LinkStatus{{Dir: req.Dir, Keys: 2}}}
		})
	}()

	if _, err := listenAt(addr); err == nil {
		t.Fatal("a second envarkd could listen")
	}

	conn, err := dialAt(ctx, addr)
	if err != nil {
		t.Fatal(err)
	}
	if err := Encode(conn, Request{Op: OpLink, Dir: "/home/me/web"}); err != nil {
		t.Fatal(err)
	}
	var res Response
	if err := Decode(bufio.NewReader(conn), &res); err != nil {
		t.Fatal(err)
	}
	conn.Close()
	if !res.OK || res.Links[0].Keys != 2 {
		t.Fatalf("response %+v", res)
	}

	ln.Close()
	if err := <-done; err != nil {
		t.Fatalf("Serve = %v", err)
	}
	if _, err := dialAt(context.Background(), addr); !errors.Is(err, ErrNotRunning) {
		t.Fatalf("dial after close = %v", err)
	}
}
