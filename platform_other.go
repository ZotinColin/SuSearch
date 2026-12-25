//go:build !windows

package main

import (
	"context"
	"errors"
	"fmt"
	"os"
)

func desktop(*service, bool) error {
	return errors.New("桌面版需要 Windows。可用 index、search 或 diagnose 命令。")
}
func alert(msg string)                                    { fmt.Fprintln(os.Stderr, msg) }
func alternateFolder() string                             { return "" }
func shellRequest(string, string) int                     { return 1 }
func limitWorker()                                        {}
func platformStats(map[string]any, string, int)           {}
func watch(context.Context, string, func(string), func()) {}
