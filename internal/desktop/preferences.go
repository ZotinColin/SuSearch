package desktop

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"

	"github.com/wlyzqm/SuSearch/internal/filetype"
)

var textModes = []string{"", "cleartype", "sharp"}

type preferences struct {
	CloseToTray bool               `json:"close_to_tray"`
	Hotkey      string             `json:"hotkey"`
	TextMode    string             `json:"text_mode,omitempty"`
	IndexTypes  filetype.Selection `json:"index_types"`
	MCPEnabled  bool               `json:"mcp_enabled,omitempty"`
	MCPToken    string             `json:"mcp_token,omitempty"` // DPAPI-protected, current Windows account
}

// Read the same selection before the initial scan for both CLI and GUI.
func IndexTypes(dir string) filetype.Selection {
	p, _ := loadPreferences(dir)
	return p.IndexTypes
}

func loadPreferences(dir string) (preferences, error) {
	defaults := preferences{IndexTypes: filetype.Default()}
	data, err := os.ReadFile(filepath.Join(dir, "settings.json"))
	if errors.Is(err, os.ErrNotExist) {
		return defaults, nil
	}
	if err != nil {
		return defaults, err
	}
	p := defaults
	if err := json.Unmarshal(data, &p); err != nil {
		return defaults, fmt.Errorf("设置文件格式错误，已使用默认设置：%w", err)
	}
	if !slices.Contains(textModes, p.TextMode) {
		p.TextMode = ""
	}
	key, err := parseHotkey(p.Hotkey)
	p.Hotkey = key.String()
	return p, err
}

func savePreferences(dir string, p preferences) error {
	if !slices.Contains(textModes, p.TextMode) {
		return errors.New("未知的文字显示模式")
	}
	key, err := parseHotkey(p.Hotkey)
	if err != nil {
		return err
	}
	p.Hotkey = key.String()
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

var errHotkeyLost = errors.New("原快捷键也无法恢复")

// Both combinations use the same WM_HOTKEY id. Restore the old registration
// if another application has already claimed the requested combination.
func replaceHotkey(oldKey, newKey string, register func(string) error, unregister func() error) error {
	key, err := parseHotkey(newKey)
	if err != nil {
		return err
	}
	newKey = key.String()
	if oldKey == newKey {
		return nil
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
				return fmt.Errorf("%w，%w：%v", err, errHotkeyLost, restoreErr)
			}
		}
		return err
	}
	return nil
}
