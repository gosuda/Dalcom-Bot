//go:build !darwin && !linux

package tui

import "os"

func enableRawMode(int) (func(), bool) {
	return func() {}, false
}

func termSize(int) (int, int) {
	return 100, 30
}

func notifyResize(chan<- os.Signal) func() {
	return func() {}
}
