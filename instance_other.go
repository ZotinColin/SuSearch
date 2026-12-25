//go:build !windows

package main

func acquireDesktop(string) (func(), bool, error) { return func() {}, false, nil }
