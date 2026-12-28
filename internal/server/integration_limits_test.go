package server

// Limits and defaults for every organization (web-console#instance-settings).
// The test needs ENVARK_TEST_DATABASE_URL and ENVARK_TEST_REDIS_URL.

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"slices"
	"strings"
	"testing"

	"github.com/FooFishes/EnvArk/internal/secrets"
)

type intSettingView struct {
	Value    int  `json:"value"`
	Default  int  `json:"default"`
	Editable bool `json:"editable"`
	Max      int  `json:"max"`
	Limited  bool `json:"limited"`
}

type intListSettingView struct {
	Value   []int `json:"value"`
	Default []int `json:"default"`
}

type instanceLimitsView struct {
	FileSizeDefault intSettingView     `json:"file_size_default"`
	FileSizeMax     intSettingView     `json:"file_size_max"`
	ExpiryReminders intListSettingView `json:"expiry_reminders"`
}

type limitedOrgSettingsView struct {
	FileSizeLimit   *intSettingView     `json:"file_size_limit"`
	ExpiryReminders *intListSettingView `json:"expiry_reminders"`
}

func TestIntegrationInstanceLimits(t *testing.T) {
	t.Parallel()
	srv, _, alice, o := certsSetup(t)
	dev := o + "/projects/web/environments/dev"

	lim := certsCall[instanceLimitsView](alice, "GET", "/instance/limits", nil)
	if lim.FileSizeDefault.Value != 1<<20 || lim.FileSizeMax.Value != 100<<20 || !slices.Equal(lim.ExpiryReminders.Value, []int{30, 14, 7, 1}) {
		t.Fatalf("built-in limits = %+v", lim)
	}

	// Organization defaults come from the instance.
	alice.must("PATCH", "/instance/limits", map[string]any{"file_size_default": 4096, "expiry_reminders": []int{5, 45}}, nil)
	st := certsCall[limitedOrgSettingsView](alice, "GET", o+"/settings", nil)
	if st.FileSizeLimit.Value != 4096 || st.FileSizeLimit.Default != 4096 || st.FileSizeLimit.Max != 100<<20 {
		t.Fatalf("org file size = %+v", st.FileSizeLimit)
	}
	if !slices.Equal(st.ExpiryReminders.Value, []int{45, 5}) || !slices.Equal(st.ExpiryReminders.Default, []int{45, 5}) {
		t.Fatalf("org reminders = %+v", st.ExpiryReminders)
	}
	var view struct {
		FileLimit int `json:"file_size_limit"`
	}
	alice.must("GET", dev, nil, &view)
	if view.FileLimit != 4096 {
		t.Fatalf("environment file limit = %d", view.FileLimit)
	}

	// An organization may set up to the maximum.
	alice.must("PATCH", o+"/settings", map[string]any{"file_size_limit": 50 << 20}, nil)
	alice.must("PATCH", "/instance/limits", map[string]any{"file_size_max": 8192}, nil)
	certsExpectField(alice, 422, "body.file_size_limit", "above_instance_max", "PATCH", o+"/settings", map[string]any{"file_size_limit": 16384})
	certsExpectField(alice, 422, "body.file_size_default", "above_max", "PATCH", "/instance/limits", map[string]any{"file_size_default": 16384})

	// A lowered maximum holds the organization to it.
	st = certsCall[limitedOrgSettingsView](alice, "GET", o+"/settings", nil)
	if st.FileSizeLimit.Value != 8192 || !st.FileSizeLimit.Limited {
		t.Fatalf("limited org file size = %+v", st.FileSizeLimit)
	}
	alice.must("GET", dev, nil, &view)
	if view.FileLimit != 8192 {
		t.Fatalf("environment file limit after lowering = %d", view.FileLimit)
	}

	// Reset follows the instance default again.
	alice.must("PATCH", o+"/settings", map[string]any{"reset": []string{"file_size_limit", "expiry_reminders"}}, nil)
	st = certsCall[limitedOrgSettingsView](alice, "GET", o+"/settings", nil)
	if st.FileSizeLimit.Value != 4096 || st.FileSizeLimit.Limited {
		t.Fatalf("reset org file size = %+v", st.FileSizeLimit)
	}
	alice.must("PATCH", "/instance/limits", map[string]any{"reset": []string{"file_size_default", "file_size_max", "expiry_reminders"}}, nil)
	lim = certsCall[instanceLimitsView](alice, "GET", "/instance/limits", nil)
	if lim.FileSizeDefault.Value != 1<<20 || lim.FileSizeMax.Value != 100<<20 {
		t.Fatalf("reset limits = %+v", lim)
	}

	// Only instance administrators see or change the limits.
	alice.must("POST", o+"/members", map[string]any{"username": "bob", "password": certsPW}, nil)
	bob := newClient(t, srv)
	bob.login("bob", certsPW)
	bob.expect(http.StatusForbidden, "forbidden", "GET", "/instance/limits", nil)
	bob.expect(http.StatusForbidden, "forbidden", "PATCH", "/instance/limits", map[string]any{"file_size_max": 2048})

	if ev := auditEvents(alice, "/instance/audit", "instance.limits_update"); len(ev) != 3 {
		t.Fatalf("limits events = %d", len(ev))
	}
}

// A file up to the largest limit an organization may set goes through, base64
// and all; a request too large for any file is refused with the current limit.
func TestIntegrationLargeFileValues(t *testing.T) {
	t.Parallel()
	_, _, alice, o := certsSetup(t)
	dev := o + "/projects/web/environments/dev"
	alice.must("PATCH", o+"/settings", map[string]any{"file_size_limit": 100 << 20}, nil)

	// 49 MiB is over 64 MiB once in base64.
	big := bytes.Repeat([]byte{0xA5}, 49<<20)
	alice.must("POST", dev+"/changes", map[string]any{"changes": []map[string]any{
		{"op": "create", "folder": "/", "key": "BIG", "value_type": "file", "file_name": "big.bin", "file": big},
	}}, nil)

	alice.must("PATCH", o+"/settings", map[string]any{"file_size_limit": 2 << 20}, nil)
	certsExpectField(alice, 422, "body.changes[0].file", "file_too_large", "POST", dev+"/changes", map[string]any{"changes": []map[string]any{
		{"op": "create", "folder": "/", "key": "OVER", "value_type": "file", "file_name": "over.bin", "file": bytes.Repeat([]byte{1}, 3<<20)},
	}})

	// Larger than any file allows: refused before it is read, naming the limit.
	size := secrets.MaxChangesBody + 1
	body := io.MultiReader(strings.NewReader(`{"changes":[{"op":"create","folder":"/","key":"HUGE","value_type":"file","file_name":"h","file":"`),
		io.LimitReader(repeatReader('A'), size))
	req, err := http.NewRequest("POST", alice.base+dev+"/changes", body)
	if err != nil {
		t.Fatal(err)
	}
	req.ContentLength = size + int64(len(`{"changes":[{"op":"create","folder":"/","key":"HUGE","value_type":"file","file_name":"h","file":"`))
	req.Header.Set("Content-Type", "application/json")
	resp, err := alice.http.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	var p struct {
		Code   string `json:"code"`
		Errors []struct {
			Location string `json:"location"`
			Value    any    `json:"value"`
		} `json:"errors"`
	}
	_ = json.NewDecoder(resp.Body).Decode(&p)
	if resp.StatusCode != http.StatusRequestEntityTooLarge || p.Code != "file_too_large" || len(p.Errors) != 1 ||
		p.Errors[0].Value != float64(2<<20) {
		t.Fatalf("oversized request: %d %+v", resp.StatusCode, p)
	}
}

// repeatReader yields the byte b forever.
type repeatReader byte

func (r repeatReader) Read(p []byte) (int, error) {
	for i := range p {
		p[i] = byte(r)
	}
	return len(p), nil
}
