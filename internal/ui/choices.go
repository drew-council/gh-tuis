package ui

import (
	"fmt"
	"strconv"

	"charm.land/lipgloss/v2"
)

// Choice is an option of [Choices]: a label, and a note that says what it
// does.
type Choice struct{ Label, Note string }

// Choices is a dialog's list of options to pick one of. Each option shows
// its number, and keys 1 to 9 pick the first nine.
type Choices struct {
	Items  []Choice
	Cursor int
	// Blurred hides the cursor, while the dialog's focus is elsewhere.
	Blurred bool
}

// Key moves the cursor or picks an option. picked is the option that enter
// or a digit picks, or -1. ok reports whether the key was the list's.
func (c *Choices) Key(key string) (picked int, ok bool) {
	n := len(c.Items)
	if n == 0 {
		return -1, false
	}
	switch key {
	case "up", "k", "ctrl+p", "shift+tab":
		c.Cursor = (c.Cursor + n - 1) % n
		return -1, true
	case "down", "j", "ctrl+n", "tab":
		c.Cursor = (c.Cursor + 1) % n
		return -1, true
	case "enter":
		return c.Cursor, true
	}
	if d, err := strconv.Atoi(key); err == nil && len(key) == 1 && d >= 1 && d <= min(n, 9) {
		c.Cursor = d - 1
		return c.Cursor, true
	}
	return -1, false
}

// Keys names the digits that pick an option, for a key hint.
func (c Choices) Keys() string {
	n := min(len(c.Items), 9)
	if n <= 1 {
		return "1"
	}
	return fmt.Sprintf("1-%d", n)
}

// Lines renders the options w columns wide, a column of margin on each
// side. The cursor's line is shaded across the whole width.
func (c Choices) Lines(s Styles, w int) []string {
	numW, labelW := len(strconv.Itoa(len(c.Items))), 0
	for _, it := range c.Items {
		labelW = max(labelW, lipgloss.Width(it.Label))
	}
	lines := make([]string, 0, len(c.Items))
	for i, it := range c.Items {
		hovered := i == c.Cursor && !c.Blurred
		num := PadLeft(strconv.Itoa(i+1), numW)
		// Only the first nine have a key.
		numSt := s.Key.Bold(true)
		if i >= 9 {
			numSt = s.Subtle
		}
		mark := "  "
		if hovered {
			mark = s.Prompt.Render("▸ ")
		}
		l := mark + numSt.Render(num) + "  " + s.Normal.Render(Pad(it.Label, labelW))
		if it.Note != "" {
			l += "  " + s.Dim.Render(it.Note)
		}
		l = " " + Pad(l, w-2) + " "
		if hovered {
			l = Shade(s.Lift(l), s.CursorBg)
		}
		lines = append(lines, l)
	}
	return lines
}
