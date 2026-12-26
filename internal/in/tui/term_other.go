//go:build !darwin && !linux

package tui

import (
	"bufio"
	"os"
)

func enableRawMode(int) (func(), bool) {
	return func() {}, false
}

// ReadPassword reads one line from r on non-Unix platforms.
func ReadPassword(_ int, r *bufio.Reader) (string, error) {
	return readPasswordLine(r)
}

func termSize(int) (int, int) {
	return 100, 30
}

func notifyResize(chan<- os.Signal) func() {
	return func() {}
}
