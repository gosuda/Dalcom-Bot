//go:build !darwin && !linux && !windows

package tui

import (
	"context"
	"errors"
	"fmt"
	"os"
	"time"
)

var errUnsupportedInteractiveTerminal = errors.New("interactive terminal prompt is not supported on this platform")

func (r *LineReader) disableEcho() (func(), error) {
	info, err := r.file.Stat()
	if err != nil {
		return nil, fmt.Errorf("stat prompt input: %w", err)
	}
	if info.Mode()&os.ModeCharDevice != 0 {
		return nil, errUnsupportedInteractiveTerminal
	}

	return func() {}, nil
}

func disableEchoFD(fd int) (func(), error) {
	if fd < 0 {
		return func() {}, nil
	}
	if fd != int(os.Stdin.Fd()) {
		return nil, errUnsupportedInteractiveTerminal
	}

	return NewLineReader(os.Stdin).disableEcho()
}

func (r *LineReader) readWait(_ context.Context, buf []byte) (int, error) {
	info, err := r.file.Stat()
	if err != nil {
		return 0, fmt.Errorf("stat prompt input: %w", err)
	}
	if info.Mode()&os.ModeCharDevice != 0 {
		return 0, errUnsupportedInteractiveTerminal
	}
	if info.Mode().IsRegular() {
		return r.file.Read(buf)
	}

	if err := r.file.SetReadDeadline(time.Now().Add(promptPoll)); err != nil {
		return 0, fmt.Errorf("set read deadline: %w", err)
	}
	n, err := r.file.Read(buf)
	_ = r.file.SetReadDeadline(time.Time{})
	if err != nil && (errors.Is(err, os.ErrDeadlineExceeded) || errors.Is(err, context.DeadlineExceeded)) {
		return 0, errPromptNotReady
	}

	return n, err
}
