package backup

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestUpgraderAppliesMigrationsBetweenVersions(t *testing.T) {
	ran := map[int64]int{}
	all := []Migration{
		{
			// Registered out of order on purpose: steps run by Version.
			Version: 5,
			Row: func(table string, row map[string]json.RawMessage) (bool, error) {
				ran[5]++
				if table != "members" {
					t.Errorf("v5 saw table %s, want the renamed one", table)
				}
				row["source"] = json.RawMessage(`"restore"`)
				return true, nil
			},
		},
		{
			Version: 4,
			Section: func(s *Section) {
				if s.Name == "org_users" {
					s.Name = "members"
					for i, c := range s.Columns {
						if c == "user" {
							s.Columns[i] = "user_id"
						}
					}
					s.Columns = append(s.Columns, "source")
				}
				if s.Name == "legacy" {
					s.Name = ""
				}
			},
			Row: func(_ string, row map[string]json.RawMessage) (bool, error) {
				ran[4]++
				if string(row["user"]) == `"ghost"` {
					return false, nil
				}
				row["user_id"] = row["user"]
				delete(row, "user")
				return true, nil
			},
		},
		{Version: 3, Row: func(string, map[string]json.RawMessage) (bool, error) {
			t.Error("v3 ran on a v3 snapshot")
			return true, nil
		}},
		{Version: 6, Row: func(string, map[string]json.RawMessage) (bool, error) {
			t.Error("v6 ran on a v5 server")
			return true, nil
		}},
	}
	up := newUpgrader(3, 5, all)

	sec := up.section(Section{Name: "org_users", Columns: []string{"org", "user"}})
	if sec.Name != "members" || strings.Join(sec.Columns, ",") != "org,user_id,source" {
		t.Fatalf("section = %+v", sec)
	}
	if dropped := up.section(Section{Name: "legacy"}); dropped.Name != "" {
		t.Fatalf("legacy table kept as %q", dropped.Name)
	}

	out, keep, err := up.row("members", []byte(`{"org":"o1","user":"alice"}`))
	if err != nil || !keep {
		t.Fatalf("row: keep=%v err=%v", keep, err)
	}
	var got map[string]string
	if err := json.Unmarshal(out, &got); err != nil {
		t.Fatal(err)
	}
	if got["user_id"] != "alice" || got["source"] != "restore" || got["org"] != "o1" || got["user"] != "" {
		t.Fatalf("row = %s", out)
	}
	if _, keep, _ := up.row("members", []byte(`{"org":"o1","user":"ghost"}`)); keep {
		t.Fatal("dropped row kept")
	}
	if ran[4] != 2 || ran[5] != 1 {
		t.Fatalf("runs = %v", ran)
	}
}

func TestUpgraderWithoutMigrationsPassesRowsThrough(t *testing.T) {
	up := newUpgrader(3, 3, []Migration{{Version: 4, Row: func(string, map[string]json.RawMessage) (bool, error) { return false, nil }}})
	raw := []byte(`{"b":1, "a":"x"}`)
	out, keep, err := up.row("users", raw)
	if err != nil || !keep || string(out) != string(raw) {
		t.Fatalf("row = %s keep=%v err=%v", out, keep, err)
	}
}
