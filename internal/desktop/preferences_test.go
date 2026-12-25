package desktop

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/wlyzqm/SuSearch/internal/filetype"
)

func TestPreferences(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "SuSearchData")
	if p, err := loadPreferences(dir); err != nil || p != (preferences{IndexTypes: filetype.Default()}) {
		t.Fatal(p, err)
	}
	if _, err := os.Stat(dir); !os.IsNotExist(err) {
		t.Fatal("loading defaults must not write settings", err)
	}
	for _, key := range []string{"", "Ctrl+Alt+S", "Ctrl+Shift+Space", "Alt+Space", "Ctrl+Alt+F", "Ctrl+X", "Win+F9", "Ctrl+Alt+Shift+Win+PageDown"} {
		want := preferences{CloseToTray: true, Hotkey: key}
		if err := savePreferences(dir, want); err != nil {
			t.Fatal(err)
		}
		if p, err := loadPreferences(dir); err != nil || p != want {
			t.Fatal(p, err)
		}
	}
	files, err := os.ReadDir(dir)
	if err != nil || len(files) != 1 || files[0].Name() != "settings.json" {
		t.Fatal(files, err)
	}
	for _, mode := range textModes {
		want := preferences{TextMode: mode, Hotkey: "F8", CloseToTray: true}
		if err := savePreferences(dir, want); err != nil {
			t.Fatal(err)
		}
		if got, err := loadPreferences(dir); err != nil || got != want {
			t.Fatal(got, err)
		}
	}
	for _, data := range []string{`{"close_to_tray":true,"hotkey":1}`, `{"hotkey":"X"}`, `{"index_types":["exe"]}`} {
		if err := os.WriteFile(filepath.Join(dir, "settings.json"), []byte(data), 0600); err != nil {
			t.Fatal(err)
		}
		if p, err := loadPreferences(dir); err == nil || p != (preferences{IndexTypes: filetype.Default()}) {
			t.Fatalf("invalid settings applied: %+v, %v", p, err)
		}
	}
}

func TestIndexTypePreferences(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "settings.json"), []byte(`{"close_to_tray":true}`), 0600); err != nil {
		t.Fatal(err)
	}
	if s := IndexTypes(dir); s != filetype.Default() || s.Enabled("json") || !s.Enabled("msg") {
		t.Fatal(s)
	}
	for _, s := range []filetype.Selection{filetype.Select([]string{"json", "sql", "php"}), 0} {
		if err := savePreferences(dir, preferences{IndexTypes: s}); err != nil {
			t.Fatal(err)
		}
		if got := IndexTypes(dir); got != s {
			t.Fatal(got)
		}
	}
}

func TestHotkey(t *testing.T) {
	for _, tc := range []struct {
		input, saved string
		mods, vk     int
	}{
		{"", "", 0, 0},
		{" alt + CTRL + s ", "Ctrl+Alt+S", 3, 'S'},
		{"Ctrl+Shift+Space", "Ctrl+Shift+Space", 6, 0x20},
		{"Win+Shift+9", "Shift+Win+9", 12, '9'},
		{"Ctrl+Alt+Shift+Win+F24", "Ctrl+Alt+Shift+Win+F24", 15, 0x87},
		{"Alt+;", "Alt+;", 1, 0xBA},
		{"Ctrl+=", "Ctrl+=", 2, 0xBB},
		{"Ctrl+Num1", "Ctrl+Num1", 2, 0x61},
		{"F9", "F9", 0, 0x78},
	} {
		key, err := parseHotkey(tc.input)
		if err != nil || key.mods != tc.mods || key.vk != tc.vk || key.String() != tc.saved {
			t.Errorf("%q: %#v, %q, %v", tc.input, key, key.String(), err)
		}
	}
	for _, key := range []string{"Ctrl", "Ctrl+", "Ctrl++X", "Ctrl+Ctrl+X", "Ctrl+Shift", "Shift+S", "Space", "Y", "5", "Ctrl+,", "F12", "Ctrl+F12", "Alt+F4", "Win+L", "Ctrl+Alt+Delete"} {
		if got, err := parseHotkey(key); err == nil || got.String() != "" {
			t.Errorf("invalid hotkey %q produced %#v, %v", key, got, err)
		}
	}
}

func TestReplaceHotkey(t *testing.T) {
	// Simulate a second application owning one combination without changing
	// the desktop's registered shortcuts.
	busy := errors.New("occupied")
	var active string
	change := func(key string) error {
		return replaceHotkey(active, key, func(next string) error {
			if active != "" {
				t.Fatalf("old hotkey %q is still registered", active)
			}
			if next == "Alt+Space" {
				return busy
			}
			active = next
			return nil
		}, func() error {
			if active == "" {
				t.Fatal("no hotkey to unregister")
			}
			active = ""
			return nil
		})
	}
	if err := change(""); err != nil || active != "" {
		t.Fatal(active, err)
	}
	if err := change("Ctrl+Alt+S"); err != nil || active != "Ctrl+Alt+S" {
		t.Fatal(active, err)
	}
	if err := change("Alt+F4"); err == nil || active != "Ctrl+Alt+S" {
		t.Fatal("accepted a reserved hotkey", active, err)
	}
	if err := change("Alt+Space"); !errors.Is(err, busy) || active != "Ctrl+Alt+S" {
		t.Fatal("old hotkey not restored", active, err)
	}
	if err := change("Ctrl+Alt+F"); err != nil || active != "Ctrl+Alt+F" {
		t.Fatal(active, err)
	}
	if err := change(""); err != nil || active != "" {
		t.Fatal(active, err)
	}
	err := replaceHotkey("Ctrl+Alt+S", "Alt+F7", func(string) error { return busy }, func() error { return nil })
	if !errors.Is(err, errHotkeyLost) || !errors.Is(err, busy) {
		t.Fatal("failed restore must leave no active shortcut", err)
	}
}
