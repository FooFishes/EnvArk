package api

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"
)

// ChangedKey names a changed key, never its value.
type ChangedKey struct {
	Folder string `json:"folder"`
	Key    string `json:"key"`
}

// Change says an environment changed. Resync is set instead when events
// were missed and every followed environment must be read again.
type Change struct {
	ID          string       `json:"-"`
	Project     string       `json:"project"`
	Environment string       `json:"environment"`
	Keys        []ChangedKey `json:"keys"`
	Deleted     bool         `json:"deleted,omitempty"`
	At          time.Time    `json:"at"`
	// Resync carries the reason of a resync event.
	Resync string `json:"-"`
}

// ResyncConnected is the Resync of the Change StreamChanges sends first each
// time it opens a stream: whatever happened while no stream was open, such
// as a lost permission, is only caught by reading every followed environment
// again, so every connection starts with a full read.
const ResyncConnected = "connected"

// StreamChanges opens the change stream of an organization for the given
// "project/env" pairs and calls fn for each event until the stream ends,
// ctx is done or fn returns an error. lastID resumes after an event; the id
// of the last event seen is returned for the next call. Once the stream is
// open, fn first gets a Change with Resync set to ResyncConnected, with or
// without lastID.
func (c *Client) StreamChanges(ctx context.Context, org string, envs []string, lastID string, fn func(Change) error) (string, error) {
	path := "/orgs/" + esc(org) + "/changes"
	if len(envs) > 0 {
		path += "?env=" + url.QueryEscape(strings.Join(envs, ","))
	}
	req, err := c.newRequest(ctx, http.MethodGet, path, nil, true)
	if err != nil {
		return lastID, err
	}
	req.Header.Set("Accept", "text/event-stream")
	if lastID != "" {
		req.Header.Set("Last-Event-ID", lastID)
	}
	// The stream outlives the client's request timeout; the server's
	// heartbeats tell a dead connection apart, see readEvents.
	hc := *c.HTTP
	hc.Timeout = 0
	res, err := hc.Do(req)
	if err != nil {
		return lastID, err
	}
	if res.StatusCode != http.StatusOK {
		if res.StatusCode == http.StatusUnauthorized {
			c.Auth.Forget()
		}
		return lastID, decode(res, nil)
	}
	defer res.Body.Close()
	// Events replayed after lastID name changed keys only: a permission
	// withdrawn while the stream was closed is caught by reading again.
	if err := fn(Change{Resync: ResyncConnected}); err != nil {
		return lastID, err
	}
	return readEvents(ctx, res.Body, lastID, fn)
}

// heartbeatTimeout ends a stream that has been silent for longer than two
// of the server's 20-second heartbeats.
var heartbeatTimeout = 50 * time.Second

// readEvents parses text/event-stream.
func readEvents(ctx context.Context, body io.ReadCloser, lastID string, fn func(Change) error) (string, error) {
	lines := make(chan string)
	errc := make(chan error, 1)
	done := make(chan struct{})
	go func() {
		sc := bufio.NewScanner(body)
		sc.Buffer(make([]byte, 64<<10), 4<<20)
		for sc.Scan() {
			select {
			case lines <- sc.Text():
			case <-done:
				return
			}
		}
		errc <- sc.Err()
	}()
	// Closing the body ends a read the scanner is blocked in.
	defer body.Close()
	defer close(done)

	var id, name string
	var data strings.Builder
	timer := time.NewTimer(heartbeatTimeout)
	defer timer.Stop()
	for {
		var line string
		select {
		case <-ctx.Done():
			return lastID, ctx.Err()
		case <-timer.C:
			return lastID, fmt.Errorf("no heartbeat from the server for %s", heartbeatTimeout)
		case err := <-errc:
			if err == nil {
				err = io.EOF
			}
			return lastID, err
		case line = <-lines:
		}
		timer.Reset(heartbeatTimeout)
		if line != "" {
			field, value, _ := strings.Cut(line, ":")
			value = strings.TrimPrefix(value, " ")
			switch field {
			case "id":
				id = value
			case "event":
				name = value
			case "data":
				if data.Len() > 0 {
					data.WriteByte('\n')
				}
				data.WriteString(value)
			}
			continue
		}
		// A blank line ends an event.
		if data.Len() > 0 || name != "" {
			var ch Change
			switch name {
			case "change", "":
				if err := json.Unmarshal([]byte(data.String()), &ch); err != nil {
					return lastID, fmt.Errorf("bad change event: %w", err)
				}
			case "resync":
				var r struct {
					Reason string `json:"reason"`
				}
				_ = json.Unmarshal([]byte(data.String()), &r)
				ch.Resync = r.Reason
				if ch.Resync == "" {
					ch.Resync = "resync"
				}
				lastID = "" // start over from now
			default:
				id, name = "", ""
				data.Reset()
				continue
			}
			ch.ID = id
			if err := fn(ch); err != nil {
				return lastID, err
			}
			if id != "" {
				lastID = id
			}
		}
		id, name = "", ""
		data.Reset()
	}
}
