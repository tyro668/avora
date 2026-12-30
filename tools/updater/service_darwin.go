package main

import "context"

func runningVersion(string) string     { return "" }
func startService(string, string) bool { return false }
func quiesce(context.Context, string, string, options, func() error, func() error) (bool, error) {
	return false, nil
}
