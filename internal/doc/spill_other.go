//go:build !windows

package doc

import "os"

func newStringSpill() (*os.File, error) {
	f, err := os.CreateTemp("", "susearch-strings-*")
	if err != nil {
		return nil, err
	}
	// Keep only the worker's open descriptor until it closes or exits.
	if err = os.Remove(f.Name()); err != nil {
		f.Close()
		return nil, err
	}
	return f, nil
}
