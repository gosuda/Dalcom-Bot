//go:build darwin || linux

package tui

import (
	"context"
	"errors"
	"io"
	"math"
	"os"
	"os/signal"
	"syscall"
	"time"

	"golang.org/x/sys/unix"
)

func enableRawMode(fd int) (func(), bool) {
	orig, err := unix.IoctlGetTermios(fd, ioctlReadTermios)
	if err != nil {
		return func() {}, false
	}

	raw := *orig
	raw.Iflag &^= unix.BRKINT | unix.ICRNL | unix.INPCK | unix.ISTRIP | unix.IXON
	raw.Oflag &^= unix.OPOST
	raw.Cflag |= unix.CS8
	raw.Lflag &^= unix.ECHO | unix.ICANON | unix.IEXTEN | unix.ISIG
	raw.Cc[unix.VMIN] = 1
	raw.Cc[unix.VTIME] = 0

	if err := unix.IoctlSetTermios(fd, ioctlWriteTermios, &raw); err != nil {
		return func() {}, false
	}

	return func() {
		_ = unix.IoctlSetTermios(fd, ioctlWriteTermios, orig)
	}, true
}

func disableEchoFD(fd int) (func(), error) {
	if fd < 0 {
		return func() {}, nil
	}
	orig, err := unix.IoctlGetTermios(fd, ioctlReadTermios)
	if errors.Is(err, unix.ENOTTY) {
		return func() {}, nil
	}
	if err != nil {
		return nil, err
	}

	noEcho := *orig
	noEcho.Lflag &^= unix.ECHO
	if err := unix.IoctlSetTermios(fd, ioctlWriteTermios, &noEcho); err != nil {
		return nil, err
	}

	return func() { _ = unix.IoctlSetTermios(fd, ioctlWriteTermios, orig) }, nil
}

func (r *LineReader) disableEcho() (func(), error) {
	return disableEchoFD(int(r.file.Fd()))
}

func (r *LineReader) readWait(ctx context.Context, buf []byte) (int, error) {
	fd := r.file.Fd()
	if fd > math.MaxInt32 {
		return 0, syscall.EBADF
	}
	poll := []unix.PollFd{{Fd: int32(fd), Events: unix.POLLIN}}
	n, err := unix.Poll(poll, int(promptPoll/time.Millisecond))
	if errors.Is(err, unix.EINTR) || (err == nil && n == 0) {
		return 0, errPromptNotReady
	}
	if err != nil {
		return 0, err
	}
	if poll[0].Revents&unix.POLLNVAL != 0 {
		return 0, syscall.EBADF
	}
	if err := ctx.Err(); err != nil {
		return 0, err
	}
	return readPromptBytes(int(fd), buf)
}

func readPromptBytes(fd int, buf []byte) (int, error) {
	n, err := unix.Read(fd, buf)
	if errors.Is(err, unix.EINTR) || errors.Is(err, unix.EAGAIN) {
		return 0, errPromptNotReady
	}
	if err != nil {
		return 0, err
	}
	if n == 0 {
		return 0, io.EOF
	}
	return n, nil
}

func termSize(fd int) (int, int) {
	ws, err := unix.IoctlGetWinsize(fd, unix.TIOCGWINSZ)
	if err != nil || ws.Col == 0 || ws.Row == 0 {
		return 100, 30
	}

	return int(ws.Col), int(ws.Row)
}

func notifyResize(ch chan<- os.Signal) func() {
	signal.Notify(ch, syscall.SIGWINCH)

	return func() {
		signal.Stop(ch)
	}
}
