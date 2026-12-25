//go:build !windows

package main

func acquireDesktop(string, bool) (func(), bool, error) { return func() {}, false, nil }
func existingIndexAccess(string) error                  { return nil }
func offerElevation(string, string) bool                { return false }
