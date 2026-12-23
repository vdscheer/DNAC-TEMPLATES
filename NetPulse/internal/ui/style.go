package ui

import (
	"os"
	"strings"
)

// Theme controls ANSI color and Unicode box-drawing behavior across Linux & Windows PowerShell.
type Theme struct {
	Color   bool
	Unicode bool
	IsTTY   bool
}

// NewTheme initializes a Theme respecting TTY status, NO_COLOR, and explicit CLI flags.
func NewTheme(noColor bool, plain bool) Theme {
	isTTY, supportsColor := initTerminal()
	if os.Getenv("NO_COLOR") != "" || noColor {
		supportsColor = false
	}
	return Theme{
		Color:   supportsColor,
		Unicode: !plain,
		IsTTY:   isTTY,
	}
}

func (t Theme) wrap(code, s string) string {
	if !t.Color {
		return s
	}
	return "\x1b[" + code + "m" + s + "\x1b[0m"
}

func (t Theme) Bold(s string) string      { return t.wrap("1", s) }
func (t Theme) Dim(s string) string       { return t.wrap("2", s) }
func (t Theme) Cyan(s string) string      { return t.wrap("36", s) }
func (t Theme) BoldCyan(s string) string  { return t.wrap("1;36", s) }
func (t Theme) Green(s string) string     { return t.wrap("32", s) }
func (t Theme) BoldGreen(s string) string { return t.wrap("1;32", s) }
func (t Theme) Yellow(s string) string    { return t.wrap("33", s) }
func (t Theme) BoldYellow(s string) string {
	return t.wrap("1;33", s)
}
func (t Theme) Red(s string) string     { return t.wrap("31", s) }
func (t Theme) BoldRed(s string) string { return t.wrap("1;31", s) }
func (t Theme) Blue(s string) string    { return t.wrap("34", s) }
func (t Theme) Magenta(s string) string { return t.wrap("35", s) }

// GradeColor styles a letter grade (A+..F) appropriately.
func (t Theme) GradeColor(grade string) string {
	badge := "[ " + grade + " ]"
	switch strings.ToUpper(grade) {
	case "A+", "A":
		return t.BoldGreen(badge)
	case "B":
		return t.BoldCyan(badge)
	case "C":
		return t.BoldYellow(badge)
	default:
		return t.BoldRed(badge)
	}
}

func (t Theme) Rule(width int) string {
	ch := "-"
	if t.Unicode {
		ch = "─"
	}
	return t.Dim(strings.Repeat(ch, width))
}

func (t Theme) HeavyRule(width int) string {
	ch := "="
	if t.Unicode {
		ch = "═"
	}
	return t.Cyan(strings.Repeat(ch, width))
}

func (t Theme) Bullet() string {
	if t.Unicode {
		return "•"
	}
	return "*"
}

func (t Theme) Arrow() string {
	if t.Unicode {
		return "→"
	}
	return "->"
}
