// Package tui renders dalbang's keyboard-first terminal interface over the /v1
// HTTP and WebSocket API, designed for calm sensory load and executive-function
// support.
package tui

import (
	"fmt"
	"strings"
)

// ThemeName identifies one of the calm or high-contrast terminal palettes.
type ThemeName string

const (
	ThemeNight        ThemeName = "night"
	ThemeSoftNight    ThemeName = "soft-night"
	ThemeDay          ThemeName = "day"
	ThemeSoftDay      ThemeName = "soft-day"
	ThemeHighContrast ThemeName = "high-contrast"
)

var themeOrder = []ThemeName{
	ThemeNight,
	ThemeSoftNight,
	ThemeDay,
	ThemeSoftDay,
	ThemeHighContrast,
}

// ParseTheme resolves raw to a known ThemeName, defaulting to ThemeNight.
func ParseTheme(raw string) (ThemeName, bool) {
	name := ThemeName(strings.ToLower(strings.TrimSpace(raw)))
	for _, candidate := range themeOrder {
		if name == candidate {
			return candidate, true
		}
	}

	return ThemeNight, false
}

// NextTheme cycles to the next palette in themeOrder.
func NextTheme(current ThemeName) ThemeName {
	for i, candidate := range themeOrder {
		if candidate == current {
			return themeOrder[(i+1)%len(themeOrder)]
		}
	}

	return ThemeNight
}

// Palette holds truecolor foreground and background styling tokens.
type Palette struct {
	Name    ThemeName
	NoColor bool
	Bg      string
	Surface string
	Text    string
	Muted   string
	Border  string
	Accent  string
	CalmOk  string
	Caution string
	Danger  string
}

// PaletteFor returns the Palette for name, stripping ANSI colors when noColor
// is set.
func PaletteFor(name ThemeName, noColor bool) Palette {
	if noColor {
		return Palette{Name: name, NoColor: true}
	}

	switch name {
	case ThemeSoftNight:
		return Palette{
			Name: name, Bg: bgRGB(33, 34, 37), Surface: bgRGB(44, 46, 51),
			Text: fgRGB(230, 228, 217), Muted: fgRGB(158, 155, 147), Border: fgRGB(76, 79, 86),
			Accent: fgRGB(218, 112, 44), CalmOk: fgRGB(135, 154, 57), Caution: fgRGB(208, 162, 21), Danger: fgRGB(209, 77, 65),
		}
	case ThemeDay:
		return Palette{
			Name: name, Bg: bgRGB(255, 252, 240), Surface: bgRGB(242, 240, 229),
			Text: fgRGB(16, 15, 15), Muted: fgRGB(111, 110, 105), Border: fgRGB(206, 205, 195),
			Accent: fgRGB(157, 67, 16), CalmOk: fgRGB(102, 128, 11), Caution: fgRGB(173, 131, 1), Danger: fgRGB(175, 48, 41),
		}
	case ThemeSoftDay:
		return Palette{
			Name: name, Bg: bgRGB(230, 228, 217), Surface: bgRGB(218, 216, 206),
			Text: fgRGB(28, 27, 26), Muted: fgRGB(102, 100, 95), Border: fgRGB(183, 181, 172),
			Accent: fgRGB(157, 67, 16), CalmOk: fgRGB(87, 112, 9), Caution: fgRGB(152, 114, 2), Danger: fgRGB(160, 47, 41),
		}
	case ThemeHighContrast:
		return Palette{
			Name: name, Bg: bgRGB(0, 0, 0), Surface: bgRGB(18, 18, 18),
			Text: fgRGB(255, 255, 255), Muted: fgRGB(215, 215, 215), Border: fgRGB(255, 255, 255),
			Accent: fgRGB(255, 214, 10), CalmOk: fgRGB(82, 255, 168), Caution: fgRGB(255, 214, 10), Danger: fgRGB(255, 107, 107),
		}
	case ThemeNight:
		fallthrough
	default:
		return Palette{
			Name: ThemeNight, Bg: bgRGB(17, 17, 19), Surface: bgRGB(28, 29, 33),
			Text: fgRGB(236, 234, 225), Muted: fgRGB(145, 143, 136), Border: fgRGB(62, 64, 70),
			Accent: fgRGB(218, 112, 44), CalmOk: fgRGB(135, 154, 57), Caution: fgRGB(208, 162, 21), Danger: fgRGB(209, 77, 65),
		}
	}
}

func fgRGB(r, g, b int) string {
	return fmt.Sprintf("\x1b[38;2;%d;%d;%dm", r, g, b)
}

func bgRGB(r, g, b int) string {
	return fmt.Sprintf("\x1b[48;2;%d;%d;%dm", r, g, b)
}

func (p Palette) paint(code, text string) string {
	if p.NoColor || code == "" || text == "" {
		return text
	}

	return code + p.Bg + text + "\x1b[0m" + p.Bg
}

func (p Palette) bold(code, text string) string {
	if p.NoColor || text == "" {
		return text
	}

	return "\x1b[1m" + code + p.Bg + text + "\x1b[0m" + p.Bg
}

func (p Palette) boldOn(bg, code, text string) string {
	if p.NoColor || text == "" {
		return text
	}
	if bg == "" {
		bg = p.Bg
	}

	return "\x1b[1m" + code + bg + text + "\x1b[0m" + p.Bg
}

func (p Palette) background(text string) string {
	if p.NoColor || text == "" || p.Bg == "" {
		return text
	}

	return p.Bg + text + "\x1b[0m" + p.Bg
}
