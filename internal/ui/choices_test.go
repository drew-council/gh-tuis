package ui

import "testing"

func TestChoicesKey(t *testing.T) {
	items := make([]Choice, 11)
	for _, tc := range []struct {
		key            string
		cursor, picked int
		ok             bool
	}{
		{"down", 1, -1, true},
		{"up", 10, -1, true},
		{"enter", 0, 0, true},
		{"3", 2, 2, true},
		{"9", 8, 8, true},
		{"0", 0, -1, false},
		{"x", 0, -1, false},
	} {
		c := Choices{Items: items}
		picked, ok := c.Key(tc.key)
		if c.Cursor != tc.cursor || picked != tc.picked || ok != tc.ok {
			t.Errorf("%q: cursor %d, picked %d, ok %v", tc.key, c.Cursor, picked, ok)
		}
	}
	c := Choices{Items: items[:2]}
	if picked, ok := c.Key("3"); picked != -1 || ok {
		t.Errorf("3 of 2: picked %d, ok %v", picked, ok)
	}
	if c.Keys() != "1-2" {
		t.Errorf("keys %q", c.Keys())
	}
}
