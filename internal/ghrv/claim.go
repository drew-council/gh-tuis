package ghrv

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"time"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"

	"github.com/drew-council/gh-tuis/internal/github"
	"github.com/drew-council/gh-tuis/internal/review"
	"github.com/drew-council/gh-tuis/internal/ui"
)

// claim is a PR the viewer is about to review without being asked by name.
// Requesting their own review tells the other reviewers that it is taken.
type claim struct {
	pr *github.ReviewPR
	// others are the people asked by name already.
	others []string
}

// claimDialog asks what to do about PRs that somebody else is asked to
// review by name.
type claimDialog struct {
	// open and several are the review to start once the viewer answers.
	open    []review.Item
	several bool
	claims  []claim
	choice  int
}

// contested are the claims on PRs that somebody else is asked to review.
func (d *claimDialog) contested() []claim {
	var out []claim
	for _, c := range d.claims {
		if len(c.others) > 0 {
			out = append(out, c)
		}
	}
	return out
}

const (
	claimJoin = iota
	claimTakeOver
	claimCancel
)

var claimChoices = [...][2]string{
	claimJoin:     {"review too", "request your review as well"},
	claimTakeOver: {"take over", "request your review, and drop theirs"},
	claimCancel:   {"cancel", "open nothing"},
}

// claims are the PRs of open that the viewer's review must be requested on
// before they open, and contested those of them that somebody else is asked
// to review by name. Teams and bots do not count as somebody else.
//
// A PR needs no claim when the viewer is asked by name,
// when they reviewed it, since their review shows already
// and a request by name would bring an approved PR back as asked again,
// or when it has a tab, which a claim came before.
func (m *Model) claims(open []review.Item) (claims, contested []claim) {
	if m.queue == nil || m.queue.Viewer == "" {
		return nil, nil
	}
	for _, it := range open {
		pr := it.PR
		reviewed := pr.Mine != nil && pr.Mine.State != "PENDING"
		_, tab := m.tabs[pr.Number]
		if pr.Direct || reviewed || tab || pr.Author == m.queue.Viewer {
			continue
		}
		c := claim{pr: pr, others: slices.Clone(pr.RequestedUsers)}
		claims = append(claims, c)
		if len(c.others) > 0 {
			contested = append(contested, c)
		}
	}
	return claims, contested
}

// claimedMsg reports the review requests a claim made.
type claimedMsg struct {
	numbers []int
	// took are the people whose requests were taken back.
	took []string
	err  error
}

// sendClaims requests the viewer's review on claims, and with takeOver takes
// back the requests of the others. The queue shows the outcome at once;
// the refresh that follows the answer corrects it.
func (m *Model) sendClaims(claims []claim, takeOver bool) tea.Cmd {
	if len(claims) == 0 {
		return nil
	}
	m.claimNote = ""
	client, viewer, now := m.gh, m.queue.Viewer, m.now()
	msg := claimedMsg{}
	for _, c := range claims {
		msg.numbers = append(msg.numbers, c.pr.Number)
		c.pr.Requested, c.pr.Direct = true, true
		if c.pr.AskedAt.IsZero() {
			c.pr.AskedAt, c.pr.AskedBy = now, viewer
		}
		if takeOver {
			c.pr.RequestedUsers = nil
			for _, login := range c.others {
				if !slices.Contains(msg.took, login) {
					msg.took = append(msg.took, login)
				}
			}
		}
	}
	m.setQueue(m.queue)
	return func() tea.Msg {
		if client == nil {
			msg.err = errors.New("not connected to GitHub yet")
			return msg
		}
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		errs := make([]error, len(claims))
		var wg sync.WaitGroup
		for i, c := range claims {
			wg.Go(func() {
				n := c.pr.Number
				if err := client.RequestReviewers(ctx, n, []string{viewer}); err != nil {
					errs[i] = fmt.Errorf("#%d: %w", n, err)
					return
				}
				if !takeOver || len(c.others) == 0 {
					return
				}
				if err := client.RemoveReviewers(ctx, n, c.others); err != nil {
					errs[i] = fmt.Errorf("#%d: %w", n, err)
				}
			})
		}
		wg.Wait()
		msg.err = errors.Join(errs...)
		return msg
	}
}

// applyClaimed says what the claim did and refreshes the queue, which is
// how a failed claim leaves the screen.
func (m Model) applyClaimed(msg claimedMsg) (tea.Model, tea.Cmd) {
	refresh := m.requestRemote()
	if msg.err != nil {
		return m, tea.Batch(
			m.setFlash("request review: "+ui.FirstLine(msg.err.Error()), true), refresh)
	}
	what := fmt.Sprintf("requested your review on #%d", msg.numbers[0])
	if n := len(msg.numbers); n > 1 {
		what = fmt.Sprintf("requested your review on %d PRs", n)
	}
	if len(msg.took) > 0 {
		what += ", took over from " + strings.Join(msg.took, ", ")
	}
	// The review's report may come first or last; either way both show.
	m.claimNote = what
	if m.flash != "" && !m.flashErr && !m.flashNote {
		what = m.flash + " · " + what
	}
	return m, tea.Batch(m.setFlash(what, false), refresh)
}

// handleClaimKey picks what to do about the contested PRs. Enter does it,
// and anything but cancel then starts the review.
func (m Model) handleClaimKey(msg tea.KeyPressMsg) (tea.Model, tea.Cmd) {
	d := m.claim
	n := len(claimChoices)
	switch msg.String() {
	case "esc", "q":
		d.choice = claimCancel
	case "up", "k", "ctrl+p", "shift+tab":
		d.choice = (d.choice + n - 1) % n
		return m, nil
	case "down", "j", "ctrl+n", "tab":
		d.choice = (d.choice + 1) % n
		return m, nil
	case "enter":
	default:
		return m, nil
	}
	m.claim, m.mode = nil, modeNormal
	if d.choice == claimCancel {
		return m, nil
	}
	claims := m.sendClaims(d.claims, d.choice == claimTakeOver)
	open := m.openReviews(d.open, d.several)
	return m, tea.Batch(claims, open, m.requestDetails())
}

// claimLines is the dialog, w columns wide, border included.
func (m Model) claimLines(w int) []string {
	s := m.st
	d := m.claim
	inner := w - 2
	pad := func(l string) string { return " " + ui.Pad(l, inner-2) + " " }

	contested := d.contested()
	body := []string{""}
	for _, c := range contested {
		body = append(body, pad(
			s.PRNum.Render(fmt.Sprintf("#%d", c.pr.Number))+" "+s.Normal.Render(c.pr.Title)))
		body = append(body, pad(
			s.Dim.Render("review is requested from ")+s.Warn.Render(strings.Join(c.others, ", "))))
	}
	if rest := len(d.claims) - len(contested); rest > 0 {
		body = append(body, pad(s.Dim.Render(
			"your review is requested on "+ui.Plural(rest, "other PR", "other PRs")+" as well")))
	}
	body = append(body, "")

	labelW := 0
	for _, c := range claimChoices {
		labelW = max(labelW, lipgloss.Width(c[0]))
	}
	for i, c := range claimChoices {
		mark, label := "  ", s.Normal.Render(ui.Pad(c[0], labelW))
		if i == d.choice {
			mark = s.Prompt.Render("▸ ")
		}
		l := pad(mark + label + "  " + s.Dim.Render(c[1]))
		if i == d.choice {
			l = ui.Shade(s.Lift(l), s.CursorBg)
		}
		body = append(body, l)
	}
	body = append(body, "")
	title := "Someone else is asked to review"
	return ui.Panel(w, s.Prompt, s.Title.Render(title), "", "", body, len(body))
}
