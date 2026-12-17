// Package ghrv is the Bubble Tea model of ghrv, the TUI for the pull
// requests that wait on your review.
package ghrv

import (
	"cmp"
	"time"

	"charm.land/bubbles/v2/spinner"
	"charm.land/bubbles/v2/textinput"
	tea "charm.land/bubbletea/v2"

	"github.com/drew-council/gh-tuis/internal/cache"
	"github.com/drew-council/gh-tuis/internal/desktop"
	"github.com/drew-council/gh-tuis/internal/github"
	"github.com/drew-council/gh-tuis/internal/review"
	"github.com/drew-council/gh-tuis/internal/ui"
)

// Options configures the TUI.
type Options struct {
	// Dir is where review commands run: the top of the repository's working
	// tree. Repo is its repository on GitHub.
	Dir  string
	Repo github.Repo
	// RemoteInterval is how often the queue is refetched from GitHub.
	RemoteInterval time.Duration
	// PollInterval is how often the open tabs are checked.
	PollInterval time.Duration
	// ReviewCmd reviews one pull request; {pr} is replaced by its number and
	// {url} by its URL.
	ReviewCmd string
	// Local says which changed files are generated, to leave them out of the
	// line counts. Nil counts every file.
	Local Local
	// Reviews decides where reviews open.
	Reviews desktop.Reviews
	// Query selects the queue, and Show the kinds of PRs it keeps.
	Query github.QueueQuery
	Show  review.Options
	// Connect returns the Remote of Repo.
	Connect func() (Remote, error)
	// Cache, when set, shows the last known queue at startup. CacheErr is
	// why it is not set.
	Cache    *cache.Cache
	CacheErr error
	// Snoozes keeps what the viewer snoozed. SnoozesErr is why it is not
	// set; without it, nothing can be snoozed.
	Snoozes    SnoozeStore
	SnoozesErr error
	// Notifier announces new review requests on the desktop. Nil announces
	// them only on the status line. Notify says whether to start with
	// notifications on.
	Notifier Notifier
	Notify   bool
	// Theme picks the colors.
	Theme ui.Theme
}

type mode int

const (
	modeNormal mode = iota
	modeFilter
	modeHelp
	modeSnooze
	modeClaim
)

// Model is the root Bubble Tea model.
type Model struct {
	opts Options
	// gh talks to the repository on GitHub, once it is connected.
	gh Remote

	queue *github.Queue
	// groups are the queue's stacks and lone PRs, hidden ones included.
	groups []review.Group
	// teams are short names of the viewer's teams.
	teams map[string]string
	// snoozes are what the viewer snoozed, as last read, and nextWake when
	// the soonest of them wakes, to bring it back on time.
	snoozes  review.Snoozes
	nextWake time.Time
	// snoozeSeq counts the snoozes made and ended here. A read that started
	// before the last of them may have missed it, and is dropped.
	snoozeSeq int
	// snooze is the open snooze dialog.
	snooze *snoozeDialog
	// claim is the open dialog about PRs that somebody else reviews.
	claim *claimDialog
	// claimNote is what the last claim did, for the report of the review
	// it came with.
	claimNote string
	// details are the details of the PRs looked at so far, by number, and
	// loadingDetails the ones being fetched.
	details        map[int]cache.Detail
	loadingDetails map[int]struct{}
	// failedDetails are the versions whose fetch failed, by number. They are
	// not asked for again until the queue refreshes.
	failedDetails map[int]string
	detailErr     error
	// rendered are the descriptions rendered so far. Copies of the model
	// share them.
	rendered map[mdKey][]string

	remoteErr  error
	lastRemote time.Time
	// cachedAt is when the queue was fetched while it comes from the cache,
	// and zero once GitHub has answered.
	cachedAt      time.Time
	loadingRemote bool
	reloadRemote  bool

	// tabs are the IDs of the open review tabs, by PR number. opened are the
	// tabs this TUI opened a moment ago, which a poll may not list yet.
	tabs   map[int]string
	opened map[int]openedTab
	// place is where a review opens, as last checked. Polls check again, in
	// case the review command was installed or removed.
	place desktop.Place

	st ui.Styles

	// shown are the groups on screen, and rows their lines.
	shown     []review.Group
	rows      []row
	cursor    int
	cursorKey string
	scroll    int
	// detailScroll is how far the detail pane is scrolled, and helpScroll
	// the help screen.
	detailScroll int
	helpScroll   int
	// expanded are the stacks, by number, that show every PR.
	expanded map[int]struct{}
	// marks are the PRs selected for review, by number.
	marks  map[int]struct{}
	visual bool
	anchor string // key of the row the visual selection started on
	// showHidden shows the requested PRs the queue leaves out.
	showHidden bool
	filter     string
	// notify says whether arrivals show desktop notifications.
	notify bool

	width, height int
	mode          mode
	pendingKey    string
	input         textinput.Model

	flash     string
	flashErr  bool
	flashNote bool // flash is neither success nor an error
	flashSeq  int

	spinner spinner.Model

	// now is the clock for relative times, fixed in tests.
	now func() time.Time
}

// New creates the model of a review queue.
func New(opts Options) Model {
	in := textinput.New()
	in.Prompt = ""
	in.CharLimit = 128
	in.Placeholder = "author, title, number, branch, or team"
	place, _ := opts.Reviews.Where(opts.ReviewCmd)
	return Model{
		opts:  opts,
		place: place,
		// Init starts the first load.
		loadingRemote:  true,
		details:        map[int]cache.Detail{},
		loadingDetails: map[int]struct{}{},
		failedDetails:  map[int]string{},
		rendered:       map[mdKey][]string{},
		tabs:           map[int]string{},
		opened:         map[int]openedTab{},
		expanded:       map[int]struct{}{},
		marks:          map[int]struct{}{},
		notify:         opts.Notify && opts.Notifier != nil,
		input:          in,
		now:            time.Now,
		spinner:        spinner.New(spinner.WithSpinner(spinner.MiniDot)),
	}.withStyles(opts.Theme.Styles())
}

// withStyles returns m drawn in st.
func (m Model) withStyles(st ui.Styles) Model {
	m.st = st
	is := textinput.DefaultStyles(st.Dark)
	is.Focused.Placeholder = st.Dim
	is.Blurred.Placeholder = st.Dim
	is.Cursor.Color = st.Text
	m.input.SetStyles(is)
	m.spinner.Style = st.Dim
	return m
}

func (m Model) Init() tea.Cmd {
	cmds := []tea.Cmd{
		m.loadCached(),
		m.loadRemote(),
		m.loadTabs(),
		m.spinner.Tick,
		pollTick(m.opts.PollInterval),
		remoteTick(m.opts.RemoteInterval),
		m.opts.Theme.Request(),
	}
	// A snooze error outlasts a cache error: snoozes are not best effort.
	if err := cmp.Or(m.opts.SnoozesErr, m.opts.CacheErr); err != nil {
		what := "cache"
		if err == m.opts.SnoozesErr {
			what = "snoozes"
		}
		cmds = append(cmds, func() tea.Msg {
			return ui.FlashMsg{Text: what + ": " + ui.FirstLine(err.Error()), Err: true}
		})
	}
	return tea.Batch(cmds...)
}

func (m Model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		m.width, m.height = msg.Width, msg.Height
		m.input.SetWidth(max(10, msg.Width-20))
		m.ensureVisible()
		m.clampDetail()
		return m, nil

	case tea.BackgroundColorMsg:
		if st, ok := m.opts.Theme.Follow(m.st, msg); ok {
			m = m.withStyles(st)
		}
		return m, nil

	case tea.KeyPressMsg:
		return m.handleKey(msg)

	case tea.MouseWheelMsg:
		if m.mode != modeNormal {
			return m, nil
		}
		delta := 3
		if msg.Mouse().Button == tea.MouseWheelUp {
			delta = -3
		}
		if listW, _ := m.layout(); msg.Mouse().X >= listW {
			m.detailScroll += delta
			m.clampDetail()
		} else {
			m.scroll += delta
			m.clampScroll()
		}
		return m, nil

	case tea.MouseClickMsg:
		if mo := msg.Mouse(); mo.Button == tea.MouseLeft && m.mode == modeNormal {
			m.click(mo.X, mo.Y)
			return m, m.requestDetails()
		}
		return m, nil

	case spinner.TickMsg:
		var cmd tea.Cmd
		m.spinner, cmd = m.spinner.Update(msg)
		return m, cmd

	case pollTickMsg:
		return m, tea.Batch(
			m.loadTabs(), m.checkPlace(), m.wakeDue(), pollTick(m.opts.PollInterval),
		)

	case placeCheckedMsg:
		m.place = msg.place
		return m, nil

	case remoteTickMsg:
		return m, tea.Batch(m.requestRemote(), remoteTick(m.opts.RemoteInterval))

	case cachedLoadedMsg:
		return m.applyCached(msg)

	case remoteLoadedMsg:
		return m.applyRemote(msg)

	case detailsLoadedMsg:
		return m.applyDetails(msg)

	case tabsLoadedMsg:
		m.applyTabs(msg)
		return m, nil

	case reviewOpenedMsg:
		return m.applyOpened(msg)

	case claimedMsg:
		return m.applyClaimed(msg)

	case execDoneMsg:
		if msg.err != nil {
			return m, tea.Batch(m.setFlash("review: "+msg.err.Error(), true), m.requestRemote())
		}
		return m, m.requestRemote()

	case ui.FlashMsg:
		flash := m.setFlash(msg.Text, msg.Err)
		if msg.Refresh {
			return m, tea.Batch(flash, m.requestRemote())
		}
		return m, flash

	case clearFlashMsg:
		if msg.seq == m.flashSeq {
			m.flash = ""
		}
		return m, nil
	}

	if m.mode == modeFilter {
		// Pastes and cursor blinks; a paste changes the filter.
		var cmd tea.Cmd
		m.input, cmd = m.input.Update(msg)
		m.setFilter(m.input.Value())
		return m, cmd
	}
	if m.mode == modeSnooze {
		var cmd tea.Cmd
		m.snooze.input, cmd = m.snooze.input.Update(msg)
		return m, cmd
	}
	return m, nil
}

type clearFlashMsg struct{ seq int }

// setNote flashes text that reports neither success nor an error.
func (m *Model) setNote(text string) tea.Cmd {
	cmd := m.setFlash(text, false)
	m.flashNote = true
	return cmd
}

func (m *Model) setFlash(text string, isErr bool) tea.Cmd {
	m.flash = text
	m.flashErr, m.flashNote = isErr, false
	m.flashSeq++
	seq := m.flashSeq
	d := 4 * time.Second
	if isErr {
		d = 10 * time.Second
	}
	return tea.Tick(d, func(time.Time) tea.Msg { return clearFlashMsg{seq} })
}

// click puts the cursor on the row under the mouse.
func (m *Model) click(x, y int) {
	listW, _ := m.layout()
	i := y - m.listTop() + m.scroll
	if x >= listW || y < m.listTop() || y >= m.listTop()+m.listHeight() || i < 0 ||
		i >= len(m.rows) {
		return
	}
	if m.navigable(i) {
		m.setCursor(i)
		m.ensureVisible()
	}
}
