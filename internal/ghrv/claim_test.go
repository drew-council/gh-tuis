package ghrv

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"testing"

	tea "charm.land/bubbletea/v2"
)

// requests records the review requests made and taken back.
type requests struct {
	Remote
	mu    sync.Mutex
	calls []string
	err   error
}

func (r *requests) RequestReviewers(_ context.Context, number int, logins []string) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.calls = append(r.calls, fmt.Sprintf("+#%d %s", number, strings.Join(logins, ",")))
	return r.err
}

func (r *requests) RemoveReviewers(_ context.Context, number int, logins []string) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.calls = append(r.calls, fmt.Sprintf("-#%d %s", number, strings.Join(logins, ",")))
	return r.err
}

// withRequests is withTabs on a GitHub that records review requests.
func withRequests(t *testing.T) (Model, *fakeTabs, *requests) {
	t.Helper()
	m, tabs := withTabs(t)
	gh := &requests{Remote: m.gh}
	m.gh = gh
	return m, tabs, gh
}

// keys sends keys and delivers what their commands report.
func keys(t *testing.T, m Model, keys ...string) Model {
	t.Helper()
	for _, k := range keys {
		msg := tea.KeyPressMsg{Code: []rune(k)[0], Text: k}
		switch k {
		case "enter":
			msg = tea.KeyPressMsg{Code: tea.KeyEnter}
		case "esc":
			msg = tea.KeyPressMsg{Code: tea.KeyEscape}
		case "down":
			msg = tea.KeyPressMsg{Code: tea.KeyDown}
		}
		next, cmd := m.Update(msg)
		m = deliver(next.(Model), cmd)
	}
	return m
}

// A PR asked of a team only is claimed as it opens.
func TestReviewRequestsViewer(t *testing.T) {
	m, tabs, gh := withRequests(t)
	m = startReview(t, onPR(t, m, 325))
	if !slices.Equal(gh.calls, []string{"+#325 drew"}) || len(tabs.opened) != 1 {
		t.Fatalf("requests %q, opened %q", gh.calls, tabs.opened)
	}
	if pr := prOf(t, m, 325); !pr.Direct {
		t.Fatal("#325 should show the viewer as asked by name at once")
	}
	want := "opened #325 in a test tab behind · requested your review on #325"
	if m.flash != want {
		t.Fatalf("flash %q, want %q", m.flash, want)
	}
}

// No request is made where the viewer is asked by name, or has reviewed.
func TestReviewLeavesRequestsAlone(t *testing.T) {
	for _, n := range []int{322, 303} {
		m, tabs, gh := withRequests(t)
		m = startReview(t, onPR(t, m, n))
		if len(gh.calls) != 0 || len(tabs.opened) != 1 || m.mode != modeNormal {
			t.Fatalf("#%d: requests %q, opened %q", n, gh.calls, tabs.opened)
		}
	}
}

// When somebody else is asked by name, a dialog asks before anything opens.
func TestReviewAsksAboutOtherReviewer(t *testing.T) {
	tests := []struct {
		name  string
		keys  []string
		calls []string
		opens int
		flash string
	}{
		{"join", []string{"enter"}, []string{"+#304 drew"}, 1, "requested your review on #304"},
		{
			"take over",
			[]string{"down", "enter"},
			[]string{"+#304 drew", "-#304 tobiasr"},
			1,
			"took over from tobiasr",
		},
		{"just open", []string{"3"}, nil, 1, "opened #304"},
		{"cancel", []string{"down", "down", "down", "enter"}, nil, 0, ""},
		{"cancel by number", []string{"4"}, nil, 0, ""},
		{"esc", []string{"esc"}, nil, 0, ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			m, tabs, gh := withRequests(t)
			m = keys(t, onPR(t, m, 304), "enter")
			if m.mode != modeClaim || len(gh.calls) != 0 || len(tabs.opened) != 0 {
				t.Fatalf("mode %v, requests %q, opened %q", m.mode, gh.calls, tabs.opened)
			}
			m = keys(t, m, tt.keys...)
			if m.mode != modeNormal || !slices.Equal(gh.calls, tt.calls) ||
				len(tabs.opened) != tt.opens {
				t.Fatalf("mode %v, requests %q, opened %q", m.mode, gh.calls, tabs.opened)
			}
			if !strings.Contains(m.flash, tt.flash) {
				t.Fatalf("flash %q", m.flash)
			}
			if tt.name == "take over" && len(prOf(t, m, 304).RequestedUsers) != 0 {
				t.Fatal("tobiasr should leave #304 at once")
			}
		})
	}
}

// A selection claims every PR that needs it; the dialog's answer covers the
// contested ones.
func TestReviewSelectionClaims(t *testing.T) {
	m, tabs, gh := withRequests(t)
	m = press(t, onPR(t, m, 305), "space", "space")
	m = keys(t, m, "enter")
	if m.mode != modeClaim || len(m.claim.contested()) != 1 || len(m.marks) != 2 {
		t.Fatalf("mode %v, marks %v", m.mode, m.marks)
	}
	m = keys(t, m, "enter")
	slices.Sort(gh.calls)
	if !slices.Equal(gh.calls, []string{"+#304 drew", "+#305 drew"}) || len(tabs.opened) != 2 ||
		len(m.marks) != 0 {
		t.Fatalf("requests %q, opened %q, marks %v", gh.calls, tabs.opened, m.marks)
	}
}

// Just open requests nothing, even on the PRs nobody else is asked of.
func TestReviewSelectionJustOpens(t *testing.T) {
	m, tabs, gh := withRequests(t)
	m = press(t, onPR(t, m, 305), "space", "space")
	m = keys(t, m, "enter", "3")
	if m.mode != modeNormal || len(gh.calls) != 0 || len(tabs.opened) != 2 {
		t.Fatalf("mode %v, requests %q, opened %q", m.mode, gh.calls, tabs.opened)
	}
	if prOf(t, m, 305).Direct {
		t.Fatal("#305 should not show the viewer as asked by name")
	}
}

func TestReviewReportsFailedRequest(t *testing.T) {
	m, tabs, gh := withRequests(t)
	gh.err = errors.New("HTTP 422: reviews may only be requested from collaborators")
	m = onPR(t, m, 325)
	cmd := (&m).startReview()
	// The review opens first, as it does when GitHub is slow to answer.
	batch := cmd().(tea.BatchMsg)
	m = deliver(deliver(m, batch[1]), batch[0])
	if len(tabs.opened) != 1 || !m.flashErr || !strings.Contains(m.flash, "#325: HTTP 422") {
		t.Fatalf("opened %q, flash %q", tabs.opened, m.flash)
	}
}
