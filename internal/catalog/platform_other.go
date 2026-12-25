//go:build !windows

package catalog

import "context"

func limitWorker()                                        {}
func platformStats(map[string]any, string, int)           {}
func watch(context.Context, string, func(string), func()) {}
