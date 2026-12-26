//go:build darwin || linux

package tui

import (
	"bufio"
	"os"
	"os/signal"
	"syscall"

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

func disableEcho(fd int) func() {
	orig, err := unix.IoctlGetTermios(fd, ioctlReadTermios)
	if err != nil {
		return func() {}
	}

	noEcho := *orig
	noEcho.Lflag &^= unix.ECHO
	if unix.IoctlSetTermios(fd, ioctlWriteTermios, &noEcho) != nil {
		return func() {}
	}

	return func() {
		_ = unix.IoctlSetTermios(fd, ioctlWriteTermios, orig)
	}
}

// ReadPassword reads one line from r with terminal echo disabled on fd.
func ReadPassword(fd int, r *bufio.Reader) (string, error) {
	restore := disableEcho(fd)
	defer restore()

	return readPasswordLine(r)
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
