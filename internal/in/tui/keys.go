package tui

import (
	"bufio"
	"errors"
	"io"
	"strings"
	"unicode/utf8"
)

// KeyKind classifies a decoded terminal keypress.
type KeyKind int

const (
	KeyRune KeyKind = iota
	KeyEnter
	KeyBackspace
	KeyCtrlC
	KeyCtrlD
	KeyCtrlB
	KeyCtrlF
	KeyCtrlT
	KeyCtrlX
	KeyCtrlU
	KeyPageUp
	KeyPageDown
	KeyAltUp
	KeyAltDown
	KeyAltAllow
	KeyAltDeny
	KeyAltNext
	KeyEscape
)

const maxPendingCSIBytes = 16

var ctrlKeyMap = map[byte]KeyKind{
	2:    KeyCtrlB,
	3:    KeyCtrlC,
	4:    KeyCtrlD,
	6:    KeyCtrlF,
	8:    KeyBackspace,
	'\n': KeyEnter,
	'\r': KeyEnter,
	20:   KeyCtrlT,
	21:   KeyCtrlU,
	24:   KeyCtrlX,
	127:  KeyBackspace,
}

var altKeyMap = map[byte]KeyKind{
	'a': KeyAltAllow,
	'A': KeyAltAllow,
	'd': KeyAltDeny,
	'D': KeyAltDeny,
	'n': KeyAltNext,
	'N': KeyAltNext,
}

var csiKeyMap = map[string]KeyKind{
	"A":    KeyPageUp,
	"B":    KeyPageDown,
	"5~":   KeyPageUp,
	"6~":   KeyPageDown,
	"1;3A": KeyAltUp,
	"1;3B": KeyAltDown,
}

// KeyEvent is one decoded terminal input event.
type KeyEvent struct {
	Kind KeyKind
	Rune rune
}

// KeyDecoder reassembles UTF-8 code points and ANSI escape sequences across
// arbitrary Read boundaries.
type KeyDecoder struct {
	buf []byte
}

// HasPending reports whether incomplete trailing bytes wait for more input or
// an escape flush timeout.
func (d *KeyDecoder) HasPending() bool {
	return len(d.buf) > 0
}

// Feed appends chunk and returns all complete KeyEvents decoded so far.
func (d *KeyDecoder) Feed(chunk []byte) []KeyEvent {
	d.buf = append(d.buf, chunk...)

	return d.drain(false)
}

// FlushEscape flushes any incomplete trailing escape or UTF-8 prefix.
func (d *KeyDecoder) FlushEscape() []KeyEvent {
	return d.drain(true)
}

func (d *KeyDecoder) drain(flush bool) []KeyEvent {
	var events []KeyEvent

	i := 0
	for i < len(d.buf) {
		ev, n := decodeOneKey(d.buf[i:], flush)
		if n == 0 {
			break
		}
		events = append(events, ev)
		i += n
	}

	if i > 0 {
		d.buf = append(d.buf[:0], d.buf[i:]...)
	}

	return events
}

// ParseKeys decodes a complete buffer of terminal bytes into KeyEvents.
func ParseKeys(buf []byte) []KeyEvent {
	var d KeyDecoder
	events := d.Feed(buf)

	return append(events, d.FlushEscape()...)
}

func decodeOneKey(b []byte, flush bool) (KeyEvent, int) {
	if kind, ok := ctrlKeyMap[b[0]]; ok {
		return KeyEvent{Kind: kind}, 1
	}

	if b[0] == 0x1b {
		return decodeEscape(b, flush)
	}

	if !utf8.FullRune(b) {
		if !flush {
			return KeyEvent{}, 0
		}

		return KeyEvent{Kind: KeyEscape}, 1
	}

	r, n := utf8.DecodeRune(b)
	if r == utf8.RuneError && n == 1 {
		return KeyEvent{Kind: KeyEscape}, 1
	}

	return KeyEvent{Kind: KeyRune, Rune: r}, n
}

func decodeEscape(b []byte, flush bool) (KeyEvent, int) {
	if len(b) == 1 {
		if !flush {
			return KeyEvent{}, 0
		}

		return KeyEvent{Kind: KeyEscape}, 1
	}

	if kind, ok := altKeyMap[b[1]]; ok {
		return KeyEvent{Kind: kind}, 2
	}

	if b[1] == '[' {
		return decodeCSI(b, flush)
	}

	return KeyEvent{Kind: KeyEscape}, 2
}

func decodeCSI(b []byte, flush bool) (KeyEvent, int) {
	end := 2
	for end < len(b) && (b[end] < 0x40 || b[end] > 0x7e) {
		end++
	}

	if end == len(b) {
		if !flush && len(b) < maxPendingCSIBytes {
			return KeyEvent{}, 0
		}

		return KeyEvent{Kind: KeyEscape}, len(b)
	}

	if kind, ok := csiKeyMap[string(b[2:end+1])]; ok {
		return KeyEvent{Kind: kind}, end + 1
	}

	return KeyEvent{Kind: KeyEscape}, end + 1
}

func readPasswordLine(r *bufio.Reader) (string, error) {
	line, err := r.ReadString('\n')
	if err != nil && (!errors.Is(err, io.EOF) || line == "") {
		return "", err
	}

	return strings.TrimRight(line, "\r\n"), nil
}
