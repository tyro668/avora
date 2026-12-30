//go:build !linux

package main

import "context"

func serveUpdates(context.Context, context.CancelFunc, string) {}
