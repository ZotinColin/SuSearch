package main

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func TestPreferences(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "SuSearchData")
	if p, err := loadPreferences(dir); err != nil || p != (preferences{}) {
		t.Fatal(p, err)
	}
	if _, err := os.Stat(dir); !os.IsNotExist(err) {
		t.Fatal("loading defaults must not write settings", err)
	}
	for _, key := range hotkeyOptions {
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
	for _, data := range []string{`{"close_to_tray":true,"hotkey":1}`, `{"hotkey":"Ctrl+X"}`} {
		if err := os.WriteFile(filepath.Join(dir, "settings.json"), []byte(data), 0600); err != nil {
			t.Fatal(err)
		}
		if p, err := loadPreferences(dir); err == nil || p != (preferences{}) {
			t.Fatalf("invalid settings applied: %+v, %v", p, err)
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
	if err := change("Alt+Space"); !errors.Is(err, busy) || active != "Ctrl+Alt+S" {
		t.Fatal("old hotkey not restored", active, err)
	}
	if err := change("Ctrl+Alt+F"); err != nil || active != "Ctrl+Alt+F" {
		t.Fatal(active, err)
	}
	if err := change(""); err != nil || active != "" {
		t.Fatal(active, err)
	}
}
