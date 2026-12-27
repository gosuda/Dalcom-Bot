//go:build windows

package tui

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"time"
	"unicode/utf16"
	"unicode/utf8"

	console "github.com/charmbracelet/x/windows"
	"golang.org/x/sys/windows"
)

func disableConsoleEcho(handle windows.Handle) (func(), error) {
	kind, err := windows.GetFileType(handle)
	if err != nil {
		return nil, fmt.Errorf("identify prompt input: %w", err)
	}
	if kind != windows.FILE_TYPE_CHAR {
		return func() {}, nil
	}
	var mode uint32
	if err := windows.GetConsoleMode(handle, &mode); err != nil {
		return nil, fmt.Errorf("read terminal mode: %w", err)
	}
	if err := windows.SetConsoleMode(handle, mode&^windows.ENABLE_ECHO_INPUT); err != nil {
		return nil, fmt.Errorf("disable terminal echo: %w", err)
	}
	return func() { _ = windows.SetConsoleMode(handle, mode) }, nil
}

func (r *LineReader) disableEcho() (func(), error) {
	conn, err := r.file.SyscallConn()
	if err != nil {
		return nil, err
	}
	var restore func()
	if controlErr := conn.Control(func(fd uintptr) {
		restore, err = disableConsoleEcho(windows.Handle(fd))
	}); controlErr != nil {
		return nil, controlErr
	}
	return restore, err
}

func disableEchoFD(fd int) (func(), error) {
	if fd < 0 {
		return func() {}, nil
	}
	return disableConsoleEcho(windows.Handle(fd))
}

func (r *LineReader) readWait(ctx context.Context, buf []byte) (int, error) {
	err := r.file.SetReadDeadline(time.Now().Add(promptPoll))
	if errors.Is(err, os.ErrNoDeadline) {
		return r.readDevice(ctx, buf)
	}
	if err != nil {
		return 0, fmt.Errorf("set prompt deadline: %w", err)
	}
	defer r.file.SetReadDeadline(time.Time{})
	n, err := r.file.Read(buf)
	if errors.Is(err, os.ErrDeadlineExceeded) {
		return n, errPromptNotReady
	}
	return n, err
}

func (r *LineReader) readDevice(ctx context.Context, buf []byte) (int, error) {
	handle := windows.Handle(r.file.Fd())
	kind, err := windows.GetFileType(handle)
	if err != nil {
		return 0, fmt.Errorf("identify prompt input: %w", err)
	}
	switch kind {
	case windows.FILE_TYPE_DISK:
		return r.file.Read(buf)
	case windows.FILE_TYPE_PIPE:
		return readPromptPipe(ctx, handle, buf)
	case windows.FILE_TYPE_CHAR:
		line, err := readConsoleLine(ctx, handle)
		if err != nil {
			return 0, err
		}
		r.pending = append(r.pending, line...)
		r.pending = append(r.pending, '\n')
		return 0, nil
	default:
		return 0, os.ErrInvalid
	}
}

func readPromptPipe(ctx context.Context, handle windows.Handle, buf []byte) (int, error) {
	process := windows.CurrentProcess()
	var owned windows.Handle
	if err := windows.DuplicateHandle(process, handle, process, &owned, 0, false, windows.DUPLICATE_SAME_ACCESS); err != nil {
		return 0, fmt.Errorf("duplicate input pipe: %w", err)
	}
	pipe := os.NewFile(uintptr(owned), "prompt input")
	closed := make(chan struct{})
	stop := context.AfterFunc(ctx, func() {
		_ = pipe.Close()
		close(closed)
	})
	n, err := pipe.Read(buf)
	if !stop() {
		<-closed
		return 0, ctx.Err()
	}
	return n, errors.Join(err, pipe.Close())
}

func nextConsoleKey(ctx context.Context, handle windows.Handle) (console.KeyEventRecord, error) {
	for ctx.Err() == nil {
		event, err := windows.WaitForSingleObject(handle, uint32(promptPoll/time.Millisecond))
		if err != nil {
			return console.KeyEventRecord{}, fmt.Errorf("wait for terminal input: %w", err)
		}
		if event == uint32(windows.WAIT_TIMEOUT) {
			continue
		}
		var record console.InputRecord
		var n uint32
		if err := console.ReadConsoleInput(handle, &record, 1, &n); err != nil {
			return console.KeyEventRecord{}, fmt.Errorf("read terminal input: %w", err)
		}
		if n == 0 || record.EventType != console.KEY_EVENT {
			continue
		}
		key := record.KeyEvent()
		if key.KeyDown && key.Char != 0 {
			return key, nil
		}
	}
	return console.KeyEventRecord{}, ctx.Err()
}

func readConsoleLine(ctx context.Context, handle windows.Handle) (string, error) {
	var mode uint32
	if err := windows.GetConsoleMode(handle, &mode); err != nil {
		return "", fmt.Errorf("read terminal mode: %w", err)
	}
	var echo io.Writer
	if mode&windows.ENABLE_ECHO_INPUT != 0 {
		echo = os.Stderr
	}
	var line []uint16
	for {
		key, err := nextConsoleKey(ctx, handle)
		if err != nil {
			return "", err
		}
		switch key.Char {
		case 3:
			return "", context.Canceled
		case 26:
			if len(line) == 0 {
				return "", io.EOF
			}
		case '\r', '\n':
			if echo != nil {
				fmt.Fprintln(echo)
			}
			return string(utf16.Decode(line)), nil
		default:
			for range key.RepeatCount {
				line = editConsoleLine(line, uint16(key.Char), echo)
			}
		}
	}
}

func editConsoleLine(line []uint16, unit uint16, echo io.Writer) []uint16 {
	if unit == '\b' && len(line) != 0 {
		end := len(line) - 1
		if end > 0 && utf16.DecodeRune(rune(line[end-1]), rune(line[end])) != utf8.RuneError {
			end--
		}
		if echo != nil {
			fmt.Fprint(echo, "\b \b")
		}
		return line[:end]
	}
	if unit < 32 {
		return line
	}
	if echo != nil {
		echoConsoleUnit(echo, line, unit)
	}
	return append(line, unit)
}

func echoConsoleUnit(out io.Writer, line []uint16, unit uint16) {
	if !utf16.IsSurrogate(rune(unit)) {
		fmt.Fprintf(out, "%c", unit)
	} else if unit >= 0xdc00 && len(line) > 0 {
		fmt.Fprintf(out, "%c", utf16.DecodeRune(rune(line[len(line)-1]), rune(unit)))
	}
}
