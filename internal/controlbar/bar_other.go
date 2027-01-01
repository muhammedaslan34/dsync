//go:build !linux

package controlbar

// The bar is only drawn on Linux so far. Elsewhere Moonlight's own
// shortcuts still work, and clipboard sharing doesn't need the bar.

var childEnv []string

// Available reports whether this computer can show the bar.
func Available() bool { return false }

// Main runs the bar process.
func Main() int { return 1 }
