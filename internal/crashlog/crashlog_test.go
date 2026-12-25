package crashlog

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/wlyzqm/SuSearch/internal/release"
)

func TestCrashOutput(t *testing.T) {
	const child = "SUSEARCH_TEST_CRASH_DB"
	if db := os.Getenv(child); db != "" {
		defer Start(db).Finish()
		panic("private document C:\\Users\\Confidential\\contract.txt\nmain.NotAFrame(0xdead)")
	}
	db := filepath.Join(t.TempDir(), "含空格 的索引.db")
	cmd := exec.Command(os.Args[0], "-test.run=^TestCrashOutput$")
	cmd.Env = append(os.Environ(), child+"="+db, "GOTRACEBACK=single")
	if _, ok := cmd.Run().(*exec.ExitError); !ok {
		t.Fatal("child failed to produce an abnormal exit")
	}
	session := Start(db)
	report := Previous(db)
	session.Finish()
	if report["type"] != "panic" || report["version"] != release.Version || report["time_source"] != "crash_output" {
		t.Fatalf("unexpected crash report: %v", report)
	}
	raw, err := json.Marshal(report)
	if err != nil || !strings.Contains(string(raw), "crashlog.TestCrashOutput:") {
		t.Fatalf("missing crash site: %v", report)
	}
	for _, private := range []string{"Confidential", "NotAFrame", "contract", "0x", ".go", "/", "\\"} {
		if strings.Contains(string(raw), private) {
			t.Fatal("crash summary contains private data")
		}
	}
	Start(db).Finish()
	if !reflect.DeepEqual(Previous(db), report) || Previous(db+".other") != nil {
		t.Fatal("clean exit changed crash history or leaked across indexes")
	}
	if _, err := os.Stat(db + ".running"); !os.IsNotExist(err) {
		t.Fatal("running marker left after a clean exit")
	}
}

func TestUncleanExitAndFatalError(t *testing.T) {
	db := filepath.Join(t.TempDir(), "index.db")
	if Previous(db) != nil {
		t.Fatal("new index should have no crash history")
	}
	for _, tc := range []struct{ trace, kind, source string }{
		{"", "unclean_exit", "session_start"},
		{"fatal error: confidential\nruntime stack:\nruntime.throw({0x01,0x02})\n\tC:\\private\\panic.go:121 +0x34\n" +
			"\ngoroutine 1 [running]:\ngithub.com/wlyzqm/SuSearch/internal/desktop.(*window).paint(0x1)\n\tC:\\private\\window_windows.go:230 +0x1\n", "fatal_error", "crash_output"},
	} {
		if err := os.WriteFile(db+".running", []byte("SuSearch 2026.12.25.8\n"+tc.trace), 0600); err != nil {
			t.Fatal(err)
		}
		Start(db).Finish()
		got := Previous(db)
		if got["type"] != tc.kind || got["time_source"] != tc.source || got["version"] != "2026.12.25.8" {
			t.Fatalf("unexpected summary: %v", got)
		}
		if tc.kind == "fatal_error" && !reflect.DeepEqual(got["stack"], []string{"runtime.throw:121", "desktop.(*window).paint:230"}) {
			t.Fatal("wrong fatal stack")
		}
	}
}
