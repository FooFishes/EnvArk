package identity

import (
	"encoding/json"
	"slices"
	"testing"
)

func TestParseOrgSettings(t *testing.T) {
	st := ParseOrgSettings(json.RawMessage(`{"file_size_limit":2097152,"expiry_reminders":[60,7]}`))
	if st.FileSizeLimit == nil || *st.FileSizeLimit != 2<<20 {
		t.Fatalf("file size limit = %v", st.FileSizeLimit)
	}
	if !slices.Equal(st.ExpiryReminders, []int{60, 7}) {
		t.Fatalf("expiry reminders = %v", st.ExpiryReminders)
	}
	for _, raw := range []string{``, `null`, `{}`, `not json`} {
		st := ParseOrgSettings(json.RawMessage(raw))
		if st.FileSizeLimit != nil || st.ExpiryReminders != nil {
			t.Errorf("ParseOrgSettings(%q) = %+v, want defaults", raw, st)
		}
	}
}
