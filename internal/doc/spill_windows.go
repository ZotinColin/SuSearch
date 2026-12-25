package doc

import (
	"crypto/rand"
	"os"
	"path/filepath"

	"golang.org/x/sys/windows"
)

// A worker can be terminated while parsing. Let the OS delete the temporary
// table even then, since it contains real document text.
func newStringSpill() (*os.File, error) {
	path := filepath.Join(os.TempDir(), "susearch-strings-"+rand.Text())
	return os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_RDWR|windows.O_FILE_FLAG_DELETE_ON_CLOSE, 0600)
}
