package tui

import "unicode/utf8"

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

// KeyEvent is one decoded terminal input event.
type KeyEvent struct {
	Kind KeyKind
	Rune rune
}

// ParseKeys decodes a chunk of raw terminal bytes into KeyEvents.
func ParseKeys(buf []byte) []KeyEvent {
	var events []KeyEvent

	for i := 0; i < len(buf); {
		ev, n := nextKey(buf[i:])
		events = append(events, ev)
		i += n
	}

	return events
}

func nextKey(b []byte) (KeyEvent, int) {
	switch b[0] {
	case 3:
		return KeyEvent{Kind: KeyCtrlC}, 1
	case 4:
		return KeyEvent{Kind: KeyCtrlD}, 1
	case 2:
		return KeyEvent{Kind: KeyCtrlB}, 1
	case 6:
		return KeyEvent{Kind: KeyCtrlF}, 1
	case 20:
		return KeyEvent{Kind: KeyCtrlT}, 1
	case 21:
		return KeyEvent{Kind: KeyCtrlU}, 1
	case 24:
		return KeyEvent{Kind: KeyCtrlX}, 1
	case '\r', '\n':
		return KeyEvent{Kind: KeyEnter}, 1
	case 127, 8:
		return KeyEvent{Kind: KeyBackspace}, 1
	case 0x1b:
		return parseEscape(b)
	default:
		r, n := utf8.DecodeRune(b)
		if r == utf8.RuneError && n == 1 {
			return KeyEvent{Kind: KeyEscape}, 1
		}

		return KeyEvent{Kind: KeyRune, Rune: r}, n
	}
}

func parseEscape(b []byte) (KeyEvent, int) {
	if len(b) == 1 {
		return KeyEvent{Kind: KeyEscape}, 1
	}

	switch b[1] {
	case 'a', 'A':
		return KeyEvent{Kind: KeyAltAllow}, 2
	case 'd', 'D':
		return KeyEvent{Kind: KeyAltDeny}, 2
	case 'n', 'N':
		return KeyEvent{Kind: KeyAltNext}, 2
	case '[':
		return parseCSI(b)
	default:
		return KeyEvent{Kind: KeyEscape}, 2
	}
}

func parseCSI(b []byte) (KeyEvent, int) {
	if len(b) >= 4 && b[2] == '5' && b[3] == '~' {
		return KeyEvent{Kind: KeyPageUp}, 4
	}
	if len(b) >= 4 && b[2] == '6' && b[3] == '~' {
		return KeyEvent{Kind: KeyPageDown}, 4
	}
	if len(b) >= 6 && string(b[:6]) == "\x1b[1;3A" {
		return KeyEvent{Kind: KeyAltUp}, 6
	}
	if len(b) >= 6 && string(b[:6]) == "\x1b[1;3B" {
		return KeyEvent{Kind: KeyAltDown}, 6
	}
	if len(b) >= 3 && b[2] == 'A' {
		return KeyEvent{Kind: KeyPageUp}, 3
	}
	if len(b) >= 3 && b[2] == 'B' {
		return KeyEvent{Kind: KeyPageDown}, 3
	}

	end := 2
	for end < len(b) && (b[end] < 0x40 || b[end] > 0x7e) {
		end++
	}
	if end < len(b) {
		end++
	}

	return KeyEvent{Kind: KeyEscape}, end
}
