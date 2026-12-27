//go:build darwin || linux || windows

package main

import (
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"os/signal"
	"runtime"
	"sync"
	"syscall"
	"testing"
	"time"

	"gosuda.org/dalbang/internal/in/tui"
)

type promptResult struct {
	email    string
	password string
	err      error
}

type promptWriteSignal struct {
	mu sync.Mutex
	// +checklocks:mu
	buf   bytes.Buffer
	ready chan struct{}
}

func newPromptWriteSignal() *promptWriteSignal {
	return &promptWriteSignal{ready: make(chan struct{}, 1)}
}

func (w *promptWriteSignal) Write(p []byte) (int, error) {
	w.mu.Lock()
	n, err := w.buf.Write(p)
	w.mu.Unlock()
	select {
	case w.ready <- struct{}{}:
	default:
	}

	return n, err
}

func (w *promptWriteSignal) String() string {
	w.mu.Lock()
	defer w.mu.Unlock()

	return w.buf.String()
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

func startPrompt(t *testing.T, ctx context.Context, in *os.File, supplied suppliedCredentials) (<-chan promptResult, *promptWriteSignal) {
	out := newPromptWriteSignal()
	ch := make(chan promptResult, 1)
	var wg sync.WaitGroup
	t.Cleanup(wg.Wait)
	wg.Go(func() {
		email, password, err := promptCredentials(ctx, out, tui.NewLineReader(in), supplied)
		ch <- promptResult{email: email, password: password, err: err}
	})

	return ch, out
}

func awaitPromptWrite(t *testing.T, out *promptWriteSignal) {
	t.Helper()

	select {
	case <-out.ready:
	case <-time.After(2 * time.Second):
		t.Fatal("prompt was not written")
	}
}

func awaitPromptResult(t *testing.T, ch <-chan promptResult, unblock func()) promptResult {
	t.Helper()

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
	t.Fatal("prompt did not return promptly")
	return promptResult{}
}

func TestPromptCredentials_StagedPipeReadsEmailAndPasswordLines(t *testing.T) {
	r, w := promptPipe(t)
	if _, err := io.WriteString(w, "user@example.com\r\ncorrect horse\r\n"); err != nil {
		t.Fatalf("write staged input: %v", err)
	}

	ctx := t.Context()
	ch, out := startPrompt(t, ctx, r, suppliedCredentials{})
	awaitPromptWrite(t, out)
	result := awaitPromptResult(t, ch, func() { _ = w.Close() })

	if result.err != nil {
		t.Fatalf("promptCredentials error = %v", result.err)
	}
	if result.email != "user@example.com" {
		t.Fatalf("email = %q, want user@example.com", result.email)
	}
	if result.password != "correct horse" {
		t.Fatal("password does not match the staged second line")
	}
	if got := out.String(); got != "Email: Password: \n" || got == result.password {
		t.Fatal("prompt output does not match the expected prompts")
	}
}

func TestPromptCredentials_SuppliedEmailAndPasswordSkipReading(t *testing.T) {
	r, w := promptPipe(t)

	ctx := t.Context()
	ch, out := startPrompt(t, ctx, r, suppliedCredentials{email: " user@example.com ", password: "supplied-password"})
	result := awaitPromptResult(t, ch, func() { _ = w.Close() })

	if result.err != nil {
		t.Fatalf("promptCredentials error = %v", result.err)
	}
	if result.email != "user@example.com" {
		t.Fatalf("email = %q, want user@example.com", result.email)
	}
	if result.password != "supplied-password" {
		t.Fatal("password does not match the supplied value")
	}
	if got := out.String(); got != "" {
		t.Fatal("prompt output was written for supplied credentials")
	}
}

func TestPromptCredentials_EOFReturnsPendingLineOrEOF(t *testing.T) {
	r, w := promptPipe(t)
	if _, err := io.WriteString(w, "user@example.com"); err != nil {
		t.Fatalf("write final line: %v", err)
	}
	_ = w.Close()

	ctx := t.Context()
	ch, _ := startPrompt(t, ctx, r, suppliedCredentials{password: "supplied-password"})
	result := awaitPromptResult(t, ch, func() { _ = w.Close() })
	if result.err != nil {
		t.Fatalf("promptCredentials error = %v", result.err)
	}
	if result.email != "user@example.com" {
		t.Fatalf("email = %q, want user@example.com", result.email)
	}
	if result.password != "supplied-password" {
		t.Fatal("password does not match the supplied value")
	}

	emptyR, emptyW := promptPipe(t)
	_ = emptyW.Close()
	ch, _ = startPrompt(t, ctx, emptyR, suppliedCredentials{password: "supplied-password"})
	result = awaitPromptResult(t, ch, func() { _ = emptyW.Close() })
	if !errors.Is(result.err, io.EOF) {
		t.Fatalf("promptCredentials error = %v, want EOF", result.err)
	}
}

func TestPromptCredentials_CancelDuringEmailPromptReturnsPromptly(t *testing.T) {
	r, w := promptPipe(t)

	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	ch, out := startPrompt(t, ctx, r, suppliedCredentials{})
	awaitPromptWrite(t, out)
	cancel()
	result := awaitPromptResult(t, ch, func() { _ = w.Close() })

	if !errors.Is(result.err, context.Canceled) {
		t.Fatalf("promptCredentials error = %v, want context canceled", result.err)
	}
	if result.email != "" || result.password != "" {
		t.Fatal("canceled email prompt returned credentials")
	}
	if got := out.String(); got != "Email: " {
		t.Fatal("prompt output does not match the email prompt")
	}
}

func TestPromptCredentials_CancelDuringPasswordPromptReturnsPromptly(t *testing.T) {
	r, w := promptPipe(t)

	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	ch, out := startPrompt(t, ctx, r, suppliedCredentials{email: "user@example.com"})
	awaitPromptWrite(t, out)
	cancel()
	result := awaitPromptResult(t, ch, func() { _ = w.Close() })

	if !errors.Is(result.err, context.Canceled) {
		t.Fatalf("promptCredentials error = %v, want context canceled", result.err)
	}
	if result.email != "" || result.password != "" {
		t.Fatal("canceled password prompt returned credentials")
	}
	if got := out.String(); got != "Password: \n" {
		t.Fatal("prompt output does not match the canceled password prompt")
	}
}

func TestPromptCredentials_SignalCancelsPasswordPrompt(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("no safe self-signal path on windows")
	}
	sigs := []os.Signal{os.Interrupt, syscall.SIGTERM}
	for _, sig := range sigs {
		t.Run(sig.String(), func(t *testing.T) {
			r, w := promptPipe(t)

			ctx, stop := signal.NotifyContext(t.Context(), os.Interrupt, syscall.SIGTERM)
			defer stop()
			ch, out := startPrompt(t, ctx, r, suppliedCredentials{email: "user@example.com"})
			awaitPromptWrite(t, out)

			proc, err := os.FindProcess(os.Getpid())
			if err != nil {
				t.Fatalf("FindProcess: %v", err)
			}
			if err := proc.Signal(sig); err != nil {
				t.Fatalf("Signal: %v", err)
			}
			result := awaitPromptResult(t, ch, func() { _ = w.Close() })

			if !errors.Is(result.err, context.Canceled) {
				t.Fatalf("promptCredentials error = %v, want context canceled", result.err)
			}
			if got := out.String(); got != "Password: \n" {
				t.Fatal("prompt output does not match the signal-canceled password prompt")
			}
		})
	}
}
