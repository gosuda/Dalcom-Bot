package tui

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"strings"
	"time"
)

var errPromptNotReady = errors.New("prompt input not ready")

const promptPoll = 10 * time.Millisecond

// ReadPassword reads one line with terminal echo disabled on fd.
func ReadPassword(fd int, r *bufio.Reader) (string, error) {
	restore, err := disableEchoFD(fd)
	if err != nil {
		return "", err
	}
	defer restore()

	return readPasswordLine(r)
}

// LineReader preserves input read past the current line for the next prompt.
type LineReader struct {
	file    *os.File
	pending []byte
}

// NewLineReader borrows f. Its caller remains responsible for closing f.
func NewLineReader(f *os.File) *LineReader {
	return &LineReader{file: f}
}

// ReadLineContext reads a line, returning an unterminated final line before EOF.
func (r *LineReader) ReadLineContext(ctx context.Context) (string, error) {
	if r == nil || r.file == nil {
		return "", os.ErrInvalid
	}

	var buf [4096]byte
	for ctx.Err() == nil {
		if i := bytes.IndexByte(r.pending, '\n'); i >= 0 {
			return r.takeLine(i + 1), nil
		}

		n, err := r.readWait(ctx, buf[:])
		r.pending = append(r.pending, buf[:n]...)
		if err == nil || errors.Is(err, errPromptNotReady) {
			continue
		}
		if errors.Is(err, io.EOF) && len(r.pending) > 0 {
			return r.takeLine(len(r.pending)), nil
		}
		return "", err
	}
	return "", ctx.Err()
}

func (r *LineReader) takeLine(end int) string {
	line := strings.TrimRight(string(r.pending[:end]), "\r\n")
	clear(r.pending[:end])
	r.pending = r.pending[end:]
	return line
}

// ReadPasswordContext restores the terminal mode before returning, even on cancellation.
func (r *LineReader) ReadPasswordContext(ctx context.Context) (string, error) {
	if r == nil || r.file == nil {
		return "", os.ErrInvalid
	}
	restore, err := r.disableEcho()
	if err != nil {
		return "", err
	}
	defer restore()

	return r.ReadLineContext(ctx)
}
