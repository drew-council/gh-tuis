package ghrv

import (
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/drew-council/gh-tuis/internal/demo/reviewdemo"
	"github.com/drew-council/gh-tuis/internal/github"
	"github.com/drew-council/gh-tuis/internal/review"
)

// notifier records notifications instead of showing them.
type notifier struct {
	mu   sync.Mutex
	sent []string
}

func (n *notifier) Notify(title, body string) error {
	n.mu.Lock()
	defer n.mu.Unlock()
	n.sent = append(n.sent, title+"\n"+body)
	return nil
}

// notified runs the commands msg starts and returns the notifications they
// show. Commands such as flash timers block, so each runs in its own
// goroutine, and the notifications are those shown within a moment.
func notified(t *testing.T, m Model, msg tea.Msg) (Model, []string) {
	t.Helper()
	n := m.opts.Notifier.(*notifier)
	n.mu.Lock()
	n.sent = nil
	n.mu.Unlock()
	next, cmd := m.Update(msg)
	var run func(tea.Cmd)
	run = func(c tea.Cmd) {
		if c == nil {
			return
		}
		go func() {
			if b, ok := c().(tea.BatchMsg); ok {
				for _, c := range b {
					run(c)
				}
			}
		}()
	}
	run(cmd)
	time.Sleep(100 * time.Millisecond)
	n.mu.Lock()
	defer n.mu.Unlock()
	return next.(Model), slices.Clone(n.sent)
}

// arrival is the demo queue with #306 newly waiting on the viewer.
func arrival() *github.Queue {
	queue := reviewdemo.Queue(testNow)
	for _, pr := range queue.PRs {
		if pr.Number == 306 {
			pr.IsDraft, pr.Requested, pr.Via = false, true, []string{"go-readability"}
			pr.AskedAt = testNow.Add(-time.Minute)
		}
	}
	return queue
}

func TestNotifyArrival(t *testing.T) {
	m := demoModel(t, 200, 50)
	m.loadingRemote = true
	_, sent := notified(t, m, remoteLoadedMsg{client: m.gh, queue: arrival(), at: testNow})
	if len(sent) != 1 || !strings.HasPrefix(sent[0], "#306 ") ||
		!strings.Contains(sent[0], "asks for your review in ") {
		t.Fatalf("sent %q, want one notification of #306", sent)
	}
}

// The first queue and a refresh without arrivals are not news.
func TestNotifyNothingNew(t *testing.T) {
	m, remote := newDemo(t, 200, 50)
	queue := reviewdemo.Queue(testNow)
	m.loadingRemote = true
	m, sent := notified(t, m, remoteLoadedMsg{client: remote, queue: queue, at: testNow})
	if len(sent) != 0 {
		t.Fatalf("first load sent %q", sent)
	}
	m.loadingRemote = true
	if _, sent = notified(
		t,
		m,
		remoteLoadedMsg{client: remote, queue: queue, at: testNow},
	); len(
		sent,
	) != 0 {
		t.Fatalf("an unchanged refresh sent %q", sent)
	}
}

func TestNotifyMuted(t *testing.T) {
	m := press(t, demoModel(t, 200, 50), "n")
	if m.notify || m.flash != "notifications muted" {
		t.Fatalf("notify %v, flash %q", m.notify, m.flash)
	}
	if !strings.Contains(m.render(), "muted") {
		t.Fatal("the header should say notifications are muted")
	}
	m.loadingRemote = true
	m, sent := notified(t, m, remoteLoadedMsg{client: m.gh, queue: arrival(), at: testNow})
	if len(sent) != 0 {
		t.Fatalf("muted, sent %q", sent)
	}
	if !strings.Contains(m.flash, "new: #306") {
		t.Fatalf("flash %q should still announce #306", m.flash)
	}
	if m = press(t, m, "n"); !m.notify || m.flash != "notifications on" {
		t.Fatalf("notify %v, flash %q", m.notify, m.flash)
	}
}

func TestNotifyWake(t *testing.T) {
	m := press(t, demoModel(t, 200, 50), "z", "enter")
	m.now = func() time.Time { return testNow.Add(time.Hour + time.Second) }
	_, sent := notified(t, m, pollTickMsg{})
	if len(sent) != 1 || !strings.HasPrefix(sent[0], "#325 ") ||
		!strings.Contains(sent[0], "Back from snooze") {
		t.Fatalf("sent %q, want one notification of #325", sent)
	}
}

// Without a notifier, n says so and the header says nothing.
func TestNotifyUnavailable(t *testing.T) {
	m := demoModel(t, 200, 50)
	m.opts.Notifier, m.notify = nil, false
	if strings.Contains(m.render(), "notify on") {
		t.Fatal("the header should not mention notifications")
	}
	if m = press(t, m, "n"); !m.flashErr {
		t.Fatalf("flash %q should be an error", m.flash)
	}
}

func TestNotifySeveral(t *testing.T) {
	m := demoModel(t, 200, 50)
	var arrived []review.Item
	for _, g := range m.groups {
		for _, it := range g.Items {
			if it.PR != nil {
				arrived = append(arrived, it)
			}
		}
	}
	if len(arrived) <= notifyShown {
		t.Fatalf("the demo has %d PRs, want more than %d", len(arrived), notifyShown)
	}
	n := m.opts.Notifier.(*notifier)
	if msg := m.notifyArrived(arrived, false)(); msg != nil {
		t.Fatalf("notify: %v", msg)
	}
	got := strings.Split(n.sent[0], "\n")
	if want := notifyShown + 2; len(got) != want ||
		!strings.HasSuffix(got[len(got)-1], " more") {
		t.Fatalf("got %q, want a title, %d PRs, and a count of the rest", got, notifyShown)
	}
}
