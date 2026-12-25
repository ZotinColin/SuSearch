package filetype

import (
	"encoding/json"
	"testing"
)

func TestRegistry(t *testing.T) {
	var all Selection
	for _, g := range Groups {
		mask := Select(g.Exts)
		if mask.Count() != len(g.Exts) || mask&all != 0 {
			t.Fatal(g.Name)
		}
		all |= mask
		for _, ext := range g.Exts {
			if Kind(ext) == "" || Default().Enabled(ext) == Technical(ext) {
				t.Fatal(ext)
			}
		}
	}
	for _, s := range []Selection{0, all, Default(), Select([]string{"docx", "json", "sql", "php"})} {
		b, err := json.Marshal(s)
		var back Selection
		if err != nil || json.Unmarshal(b, &back) != nil || s != back {
			t.Fatal(s, string(b), err)
		}
	}
	for _, bad := range []string{"exe", "zip", "dll", "xlsb", "jpg", ""} {
		if Supported(bad) || Select([]string{bad}) != 0 {
			t.Fatal(bad)
		}
	}
	if Ext("D:\\Code\\schema.SQL") != "sql" || !IsTable("et") || !HasContext("json") {
		t.Fatal("registry classification")
	}
}
