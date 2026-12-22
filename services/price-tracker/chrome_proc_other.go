//go:build !linux

package pricetracker

import "github.com/chromedp/chromedp"

// chromeProcessOptions: the process hardening is Linux-only (the bot's image).
func chromeProcessOptions(string) []chromedp.ExecAllocatorOption { return nil }
