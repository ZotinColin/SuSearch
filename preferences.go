package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
)

type preferences struct {
	CloseToTray bool   `json:"close_to_tray"`
	Hotkey      string `json:"hotkey"`
}

var hotkeyOptions = []string{"", "Ctrl+Alt+S", "Ctrl+Shift+Space", "Alt+Space", "Ctrl+Alt+F"}

func validateHotkey(key string) error {
	if !slices.Contains(hotkeyOptions, key) {
		return errors.New("不支持此快捷键，请重新选择")
	}
	return nil
}

func loadPreferences(dir string) (preferences, error) {
	data, err := os.ReadFile(filepath.Join(dir, "settings.json"))
	if errors.Is(err, os.ErrNotExist) {
		return preferences{}, nil
	}
	if err != nil {
		return preferences{}, err
	}
	var p preferences
	if err := json.Unmarshal(data, &p); err != nil {
		return preferences{}, fmt.Errorf("设置文件格式错误，已使用默认设置：%w", err)
	}
	if err := validateHotkey(p.Hotkey); err != nil {
		p.Hotkey = ""
		return p, err
	}
	return p, nil
}

func savePreferences(dir string, p preferences) error {
	if err := validateHotkey(p.Hotkey); err != nil {
		return err
	}
	if err := os.MkdirAll(dir, 0700); err != nil {
		return err
	}
	// Keep the existing settings intact if writing the new file fails.
	f, err := os.CreateTemp(dir, ".settings-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	writeErr := json.NewEncoder(f).Encode(p)
	closeErr := f.Close()
	if writeErr != nil {
		return writeErr
	}
	if closeErr != nil {
		return closeErr
	}
	return os.Rename(f.Name(), filepath.Join(dir, "settings.json"))
}

// Both combinations use the same WM_HOTKEY id. Restore the old registration
// if another application has already claimed the requested combination.
func replaceHotkey(oldKey, newKey string, register func(string) error, unregister func() error) error {
	if oldKey == newKey {
		return nil
	}
	if err := validateHotkey(newKey); err != nil {
		return err
	}
	if oldKey != "" {
		if err := unregister(); err != nil {
			return err
		}
	}
	if newKey == "" {
		return nil
	}
	if err := register(newKey); err != nil {
		if oldKey != "" {
			if restoreErr := register(oldKey); restoreErr != nil {
				return fmt.Errorf("%w，原快捷键也无法恢复：%v", err, restoreErr)
			}
		}
		return err
	}
	return nil
}
