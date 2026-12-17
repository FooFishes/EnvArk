package identity

import "testing"

func TestInstanceFileSizeLimit(t *testing.T) {
	n := func(v int) *int { return &v }
	cases := []struct {
		name    string
		inst    InstanceLimits
		org     OrgSettings
		want    int
		limited bool
	}{
		{"built-in default", InstanceLimits{}, OrgSettings{}, DefaultFileSizeLimit, false},
		{"instance default", InstanceLimits{FileSizeDefault: n(4096)}, OrgSettings{}, 4096, false},
		{"default above a lowered max", InstanceLimits{FileSizeDefault: n(8192), FileSizeMax: n(4096)}, OrgSettings{}, 4096, false},
		{"org value", InstanceLimits{FileSizeMax: n(1 << 20)}, OrgSettings{FileSizeLimit: n(2048)}, 2048, false},
		{"org above the max", InstanceLimits{FileSizeMax: n(4096)}, OrgSettings{FileSizeLimit: n(8192)}, 4096, true},
	}
	for _, c := range cases {
		got, limited := c.inst.FileSizeLimit(c.org)
		if got != c.want || limited != c.limited {
			t.Errorf("%s: got %d %v, want %d %v", c.name, got, limited, c.want, c.limited)
		}
	}
}
