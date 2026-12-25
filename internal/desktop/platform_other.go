//go:build !windows

package desktop

import (
	"errors"
	"fmt"
	"os"

	"github.com/wlyzqm/SuSearch/internal/catalog"
)

func Run(*catalog.Service, bool) error {
	return errors.New("桌面版需要 Windows。可用 index、search 或 diagnose 命令。")
}
func Alert(msg string)        { fmt.Fprintln(os.Stderr, msg) }
func AlternateFolder() string { return "" }
