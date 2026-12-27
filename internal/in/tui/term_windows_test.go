//go:build windows

package tui_test

import (
	"bufio"
	"context"
	"errors"
	"io"
	"os"
	"testing"
	"time"

	"gosuda.org/dalbang/internal/in/tui"
)

type promptLineResult struct {
	line string
	err  error
}

func awaitPromptLine(t *testing.T, read func() (string, error), unblock func()) promptLineResult {
	t.Helper()

	ch := make(chan promptLineResult, 1)
	go func() {
		line, err := read()
		ch <- promptLineResult{line: line, err: err}
	}()

	select {
	case result := <-ch:
		return result
	case <-time.After(2 * time.Second):
	}

	unblock()
	select {
	case <-ch:
	case <-time.After(time.Second):
	}
	t.Fatal("prompt read did not return promptly")

	return promptLineResult{}
}

func promptPipe(t *testing.T) (*os.File, *os.File) {
	t.Helper()

	r, w, err := os.Pipe()
	if err != nil {
		t.Fatalf("os.Pipe: %v", err)
	}
	t.Cleanup(func() {
		_ = r.Close()
		_ = w.Close()
	})

	return r, w
}

func TestLineReader_WindowsPipePasswordReadsSecondStagedLine(t *testing.T) {
	r, w := promptPipe(t)
	if _, err := io.WriteString(w, "user@example.com\r\ncorrect horse\r\n"); err != nil {
		t.Fatalf("write staged input: %v", err)
	}

	lines := tui.NewLineReader(r)
	email := awaitPromptLine(t, func() (string, error) {
		return lines.ReadLineContext(t.Context())
	}, func() { _ = w.Close() })
	if email.err != nil || email.line != "user@example.com" {
		t.Fatalf("email = %q, %v; want user@example.com", email.line, email.err)
	}

	password := awaitPromptLine(t, func() (string, error) {
		return lines.ReadPasswordContext(t.Context())
	}, func() { _ = w.Close() })
	if password.err != nil || password.line != "correct horse" {
		t.Fatalf("password = %q, %v; want correct horse", password.line, password.err)
	}
}

func TestLineReader_WindowsPipePasswordCancelWithoutInput(t *testing.T) {
	r, w := promptPipe(t)

	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()

	lines := tui.NewLineReader(r)
	ch := make(chan promptLineResult, 1)
	go func() {
		line, err := lines.ReadPasswordContext(ctx)
		ch <- promptLineResult{line: line, err: err}
	}()

	select {
	case <-time.After(50 * time.Millisecond):
	case result := <-ch:
		t.Fatalf("password read = %q, %v before cancellation", result.line, result.err)
	}
	cancel()

	select {
	case result := <-ch:
		if result.line != "" || !errors.Is(result.err, context.Canceled) {
			t.Fatalf("password read = %q, %v; want context canceled", result.line, result.err)
		}
	case <-time.After(2 * time.Second):
		_ = w.Close()
		t.Fatal("password read did not return promptly after cancellation")
	}
}

func TestReadPassword_WindowsPipeFDReadsLine(t *testing.T) {
	r, w := promptPipe(t)
	if _, err := io.WriteString(w, "hunter2\r\n"); err != nil {
		t.Fatalf("write staged input: %v", err)
	}

	result := awaitPromptLine(t, func() (string, error) {
		return tui.ReadPassword(int(r.Fd()), bufio.NewReader(r))
	}, func() { _ = w.Close() })
	if result.err != nil || result.line != "hunter2" {
		t.Fatalf("password = %q, %v; want hunter2", result.line, result.err)
	}
}
