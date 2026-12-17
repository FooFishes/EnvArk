package api

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"
)

func init() { pollUnit = time.Millisecond }

func problem(w http.ResponseWriter, status int, code string) {
	w.Header().Set("Content-Type", "application/problem+json")
	w.WriteHeader(status)
	fmt.Fprintf(w, `{"status":%d,"code":%q,"title":%q}`, status, code, code)
}

func TestDeviceLoginWaitsThroughPendingAndSlowDown(t *testing.T) {
	var polls int
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/v1/auth/cli/device":
			var in map[string]string
			_ = json.NewDecoder(r.Body).Decode(&in)
			if in["device_name"] != "laptop" {
				t.Errorf("device_name = %q", in["device_name"])
			}
			fmt.Fprint(w, `{"device_code":"evd_x","user_code":"WDJB-MJHT","verification_uri":"/cli/confirm","verification_uri_complete":"/cli/confirm?code=WDJB-MJHT","expires_in":600,"interval":5}`)
		case "/api/v1/auth/cli/token":
			polls++
			switch polls {
			case 1:
				problem(w, 400, CodePending)
			case 2:
				problem(w, 429, CodeSlowDown)
			default:
				fmt.Fprint(w, `{"access_token":"evc_t","token_type":"Bearer","user":{"id":"u","username":"alice","display_name":"Alice"},"orgs":[{"slug":"acme","name":"Acme"}],"device":{"id":"d","name":"laptop"}}`)
			}
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	c := New(srv.URL+"/", nil)
	d, err := c.StartDeviceLogin(context.Background(), "laptop")
	if err != nil {
		t.Fatal(err)
	}
	if got := c.URL(d.VerificationURIComplete); got != srv.URL+"/cli/confirm?code=WDJB-MJHT" {
		t.Fatalf("URL = %s", got)
	}
	login, err := c.WaitDeviceLogin(context.Background(), d)
	if err != nil {
		t.Fatal(err)
	}
	if login.AccessToken != "evc_t" || login.User.Username != "alice" || len(login.Orgs) != 1 || polls != 3 {
		t.Fatalf("login %+v after %d polls", login, polls)
	}
}

func TestDeviceLoginOutcomes(t *testing.T) {
	cases := map[string]error{CodeAccessDenied: ErrLoginDenied, CodeExpiredToken: ErrLoginExpired, CodeInvalidGrant: ErrLoginExpired}
	for code, want := range cases {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			status := map[string]int{CodeAccessDenied: 403, CodeExpiredToken: 410, CodeInvalidGrant: 400}[code]
			problem(w, status, code)
		}))
		_, err := New(srv.URL, nil).WaitDeviceLogin(context.Background(), &DeviceLogin{DeviceCode: "evd_x", ExpiresIn: 600, Interval: 1})
		srv.Close()
		if !errors.Is(err, want) {
			t.Errorf("%s: err = %v, want %v", code, err, want)
		}
	}
}

func TestDeviceLoginGivesUpAfterExpiry(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { problem(w, 400, CodePending) }))
	defer srv.Close()
	_, err := New(srv.URL, nil).WaitDeviceLogin(context.Background(), &DeviceLogin{DeviceCode: "evd_x", ExpiresIn: 20, Interval: 5})
	if !errors.Is(err, ErrLoginExpired) {
		t.Fatalf("err = %v", err)
	}
}

// refreshing hands out a new token each time the old one is forgotten.
type refreshing struct {
	mu     sync.Mutex
	n      int
	forgot int
}

func (r *refreshing) Token(context.Context) (string, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	return fmt.Sprintf("evm_%d", r.n), nil
}

func (r *refreshing) Forget() {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.n++
	r.forgot++
}

func TestReadValuesRetriesOnceWithAFreshToken(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/v1/orgs/acme/projects/web/environments/dev/values" || r.Method != http.MethodPost {
			http.NotFound(w, r)
			return
		}
		if r.Header.Get("Authorization") != "Bearer evm_1" {
			problem(w, 401, "unauthenticated")
			return
		}
		body, _ := io.ReadAll(r.Body)
		if string(body) != `{"folder":"/api"}` {
			t.Errorf("body = %s", body)
		}
		fmt.Fprint(w, `{"project":"web","environment":"dev","folder":"/api","values":[{"folder":"/api","key":"A","version":1,"value_type":"text","value":"x"},{"folder":"/api","key":"CERT","version":2,"value_type":"file","file":"cGVt","file_name":"tls.pem"}],"unreadable":[{"folder":"/api","key":"B","reason":"forbidden"}]}`)
	}))
	defer srv.Close()
	auth := &refreshing{}
	v, err := New(srv.URL, auth).ReadValues(context.Background(), "acme", "web", "dev", "/api")
	if err != nil {
		t.Fatal(err)
	}
	if auth.forgot != 1 || len(v.Values) != 2 || v.Values[0].Text() != "x" || string(v.Values[1].File) != "pem" || !v.Values[1].IsFile() || len(v.Unreadable) != 1 {
		t.Fatalf("values %+v, forgot %d", v, auth.forgot)
	}

	_, err = New(srv.URL, StaticToken("evm_bad")).ReadValues(context.Background(), "acme", "web", "dev", "/api")
	if Status(err) != 401 || Code(err) != "unauthenticated" {
		t.Fatalf("err = %v", err)
	}
}

func TestStreamChanges(t *testing.T) {
	var gotLast, gotEnv string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotLast = r.Header.Get("Last-Event-ID")
		gotEnv = r.URL.Query().Get("env")
		w.Header().Set("Content-Type", "text/event-stream")
		fmt.Fprint(w, "retry: 3000\n\n")
		fmt.Fprint(w, ": heartbeat\n\n")
		fmt.Fprint(w, "id: 5-0\nevent: change\ndata: {\"project\":\"web\",\"environment\":\"dev\",\"keys\":[{\"folder\":\"/\",\"key\":\"A\"}],\"at\":\"2026-12-11T00:00:00Z\"}\n\n")
		fmt.Fprint(w, "event: other\ndata: {}\n\n")
		fmt.Fprint(w, "id: 6-0\nevent: change\ndata: {\"project\":\"web\",\"environment\":\"prod\",\"keys\":[],\"deleted\":true,\"at\":\"2026-12-11T00:00:01Z\"}\n\n")
		fmt.Fprint(w, "event: resync\ndata: {\"reason\":\"history_trimmed\"}\n\n")
	}))
	defer srv.Close()

	var got []Change
	last, err := New(srv.URL, StaticToken("evc_t")).StreamChanges(context.Background(), "acme", []string{"web/dev", "web/prod"}, "4-0", func(c Change) error {
		got = append(got, c)
		return nil
	})
	if !errors.Is(err, io.EOF) {
		t.Fatalf("err = %v", err)
	}
	if gotLast != "4-0" || gotEnv != "web/dev,web/prod" {
		t.Fatalf("request Last-Event-ID %q env %q", gotLast, gotEnv)
	}
	// A resumed stream also starts with a full read: what happened while it
	// was closed, such as a withdrawn permission, is not among the events.
	if len(got) != 4 || got[0].Resync != ResyncConnected || got[1].ID != "5-0" || got[1].Keys[0].Key != "A" || !got[2].Deleted || got[3].Resync != "history_trimmed" {
		t.Fatalf("events %+v", got)
	}
	if last != "" {
		t.Fatalf("a resync restarts from now, last = %q", last)
	}
}

func TestStreamEndsWithoutHeartbeat(t *testing.T) {
	old := heartbeatTimeout
	heartbeatTimeout = 30 * time.Millisecond
	defer func() { heartbeatTimeout = old }()

	r, w := io.Pipe()
	defer w.Close()
	go fmt.Fprint(w, ": heartbeat\n\n")
	last, err := readEvents(context.Background(), r, "1-0", func(Change) error { return nil })
	if err == nil || !strings.Contains(err.Error(), "no heartbeat") || last != "1-0" {
		t.Fatalf("readEvents = %q, %v", last, err)
	}
}
