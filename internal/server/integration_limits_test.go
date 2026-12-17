package server

// Limits and defaults for every organization (web-console#instance-settings).
// The test needs ENVARK_TEST_DATABASE_URL and ENVARK_TEST_REDIS_URL.

import (
	"net/http"
	"slices"
	"testing"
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
