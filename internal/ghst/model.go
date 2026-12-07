// Package ghst is the Bubble Tea model of ghst, the TUI for gh-stack stacks.
package ghst

import (
	"fmt"
	"time"

	"charm.land/bubbles/v2/spinner"
	"charm.land/bubbles/v2/textinput"
	tea "charm.land/bubbletea/v2"

	"github.com/drew-council/gh-tuis/internal/cache"
	"github.com/drew-council/gh-tuis/internal/desktop"
	"github.com/drew-council/gh-tuis/internal/github"
	"github.com/drew-council/gh-tuis/internal/stack"
	"github.com/drew-council/gh-tuis/internal/ui"
)

// Options configures the TUI.
type Options struct {
	// RemoteInterval is how often PR and CI state is refetched from GitHub.
	RemoteInterval time.Duration
	// PollInterval is how often local refs are checked for changes.
	PollInterval time.Duration
	// StackNumber, when set, is the stack shown at startup.
	StackNumber int
	// ReviewCmd is the review command; {range} is replaced by base..head.
	ReviewCmd string
	// ReviewPRCmd reviews a single branch that has an open PR, draft or ready;
	// {pr} is replaced by the PR number. Empty always reviews the commit range.
	ReviewPRCmd string
	// Reviews decides where reviews open.
	Reviews desktop.Reviews
	// Connect returns the Remote for the stack file's "host:owner/name".
	// Nil connects to GitHub as the gh CLI's user.
	Connect func(repository string) (Remote, error)
	// Cache, when set, shows the last known GitHub state at startup and
	// keeps the reviewer list between runs. CacheErr is why it is not set.
	Cache    *cache.Cache
	CacheErr error
	// Theme picks the colors.
	Theme ui.Theme
}

type mode int

const (
	modeNormal mode = iota
	modePrompt
	modeConfirm
	modeHelp
	modeReviewers
)

// Model is the root Bubble Tea model.
type Model struct {
	opts  Options
	local Local

	snap *stack.Snapshot
	prs  map[string]*github.PR
	// pinned is the stack key chosen with [ and ], which overrides following
	// the checked out branch until the checked out branch changes.
	pinned        string
	pinnedCurrent string

	localErr   error
	remoteErr  error
	lastRemote time.Time
	// cachedAt is when the oldest of prs was fetched while they come from
	// the cache, and zero once GitHub has answered.
	cachedAt      time.Time
	loadingLocal  bool
	reloadLocal   bool
	loadingRemote bool
	reloadRemote  bool
	fingerprint   string
	// ghStackWarning says what is wrong with the installed gh stack, or "".
	ghStackWarning string
	// gh talks to the stack's repository on GitHub, once it is resolved.
	gh Remote

	// reviewers are the people who can review PRs in the repository, loaded
	// in the background after the first remote load, or from the cache.
	// reviewersAt is when they were fetched.
	reviewers        []github.Reviewer
	reviewersLoaded  bool
	reviewersAt      time.Time
	loadingReviewers bool
	reviewersErr     error
	// suggested are GitHub's reviewer suggestions by PR number, loaded in the
	// background for drafts that need reviewers.
	suggested        map[int]suggestion
	loadingSuggested bool

	st ui.Styles

	rows      []row
	cursor    int
	cursorKey string
	scroll    int
	// helpScroll is how far the help screen is scrolled.
	helpScroll int
	expanded   map[string]bool
	marks      map[string]bool
	visual     bool
	anchor     string // branch name the visual selection started on

	width, height int
	mode          mode
	pendingKey    string

	input      textinput.Model
	promptKind promptKind
	confirm    *confirmState
	picker     *pickerState
	wizard     *wizardState

	op          *opState
	queue       []pendingOp
	output      []string
	outputTitle string
	outputState opStatus
	showOutput  bool

	flash     string
	flashErr  bool
	flashNote bool // flash is neither success nor an error
	flashSeq  int

	spinner spinner.Model

	// now is the clock for relative times, fixed in tests.
	now func() time.Time
}

// New creates the model for the stacks of local.
func New(local Local, opts Options) Model {
	if opts.Connect == nil {
		opts.Connect = connectGitHub
	}
	in := textinput.New()
	in.Prompt = ""
	in.CharLimit = 256
	return Model{
		opts:  opts,
		local: local,
		// Init starts the first local load.
		loadingLocal: true,
		prs:          map[string]*github.PR{},
		expanded:     map[string]bool{},
		marks:        map[string]bool{},
		input:        in,
		now:          time.Now,
		spinner:      spinner.New(spinner.WithSpinner(spinner.MiniDot)),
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
		m.loadLocal(),
		m.checkGHStack(),
		m.spinner.Tick,
		pollTick(m.opts.PollInterval),
		remoteTick(m.opts.RemoteInterval),
		m.opts.Theme.Request(),
	}
	if err := m.opts.CacheErr; err != nil {
		cmds = append(cmds, func() tea.Msg {
			return ui.FlashMsg{Text: "cache: " + ui.FirstLine(err.Error()), Err: true}
		})
	}
	return tea.Batch(cmds...)
}

func (m Model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		m.width, m.height = msg.Width, msg.Height
		m.input.SetWidth(max(10, msg.Width-20))
		// Branch heights depend on the width.
		m.rebuild()
		m.ensureVisible()
		return m, nil

	case tea.BackgroundColorMsg:
		if st, ok := m.opts.Theme.Follow(m.st, msg); ok {
			m = m.withStyles(st)
		}
		return m, nil

	case tea.KeyPressMsg:
		return m.handleKey(msg)

	case tea.MouseWheelMsg:
		if m.mode == modeReviewers {
			switch msg.Mouse().Button {
			case tea.MouseWheelUp:
				m.picker.move(-1)
			case tea.MouseWheelDown:
				m.picker.move(1)
			}
			m.ensurePickerVisible()
			return m, nil
		}
		switch msg.Mouse().Button {
		case tea.MouseWheelUp:
			m.scroll -= 3
		case tea.MouseWheelDown:
			m.scroll += 3
		}
		m.clampScroll()
		return m, nil

	case tea.MouseClickMsg:
		if mo := msg.Mouse(); mo.Button == tea.MouseLeft && m.mode == modeNormal {
			return m, m.click(mo.X, mo.Y)
		}
		return m, nil

	case spinner.TickMsg:
		var cmd tea.Cmd
		m.spinner, cmd = m.spinner.Update(msg)
		return m, cmd

	case pollTickMsg:
		return m, tea.Batch(m.fingerprintCmd(), pollTick(m.opts.PollInterval))

	case fingerprintMsg:
		if msg.value != m.fingerprint {
			m.fingerprint = msg.value
			return m, m.requestLocal()
		}
		return m, nil

	case ghStackMsg:
		m.ghStackWarning = msg.check.Warning()
		// The note takes a line from the body.
		m.ensureVisible()
		return m, nil

	case remoteTickMsg:
		return m, tea.Batch(m.requestRemote(), m.requestLocal(), remoteTick(m.opts.RemoteInterval))

	case localLoadedMsg:
		return m.applyLocal(msg)

	case remoteLoadedMsg:
		return m.applyRemote(msg)

	case cachedLoadedMsg:
		return m.applyCached(msg), nil

	case reviewersLoadedMsg:
		return m.applyReviewers(msg)

	case suggestedLoadedMsg:
		return m.applySuggested(msg)

	case reviewersRequestedMsg:
		if msg.err != nil {
			text := msg.err.Error()
			if msg.ready {
				text += ": left as a draft"
			}
			return m, m.setFlash(text, true)
		}
		if !msg.ready {
			return m, m.setFlash(
				fmt.Sprintf("requested review on #%d from %s", msg.num, msg.who),
				false,
			)
		}
		title, name, args := draftToggle([]string{fmt.Sprint(msg.num)}, false)
		return m, m.runQuietOp(title+" → "+msg.who, name, args...)

	case opLineMsg:
		m.appendOutput(msg.line)
		return m, waitOp(msg.ch)

	case opDoneMsg:
		return m.finishOp(msg)

	case execDoneMsg:
		return m.finishExec(msg)

	case ui.FlashMsg:
		flash := m.setFlash(msg.Text, msg.Err)
		if msg.Refresh {
			return m, tea.Batch(flash, m.requestLocal(), m.requestRemote())
		}
		return m, flash

	case clearFlashMsg:
		if msg.seq == m.flashSeq {
			m.flash = ""
		}
		return m, nil
	}

	switch m.mode {
	case modePrompt:
		var cmd tea.Cmd
		m.input, cmd = m.input.Update(msg)
		return m, cmd
	case modeReviewers:
		// Pastes and cursor blinks; a paste changes the filter.
		var cmd tea.Cmd
		m.input, cmd = m.input.Update(msg)
		m.filterPicker()
		return m, cmd
	}
	return m, nil
}

type clearFlashMsg struct{ seq int }

// setNote flashes text that reports neither success nor an error, such as a
// cancelled prompt.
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

// prFor returns the best known PR for branch index i: live remote data when
// available, otherwise nil (the header then falls back to the stack file).
func (m *Model) prFor(i int) *github.PR {
	if m.snap == nil || i < 0 || i >= len(m.snap.Branches) {
		return nil
	}
	return m.prs[m.snap.Branches[i].Name]
}

// prURL returns the PR URL for branch i from remote data or the stack file.
func (m *Model) prURL(i int) string {
	if pr := m.prFor(i); pr != nil {
		return pr.URL
	}
	if b := m.snap.Branches[i]; b.PR != nil {
		return b.PR.URL
	}
	return ""
}

// prNumber returns the PR number for branch i, or 0.
func (m *Model) prNumber(i int) int {
	if pr := m.prFor(i); pr != nil {
		return pr.Number
	}
	if b := m.snap.Branches[i]; b.PR != nil {
		return b.PR.Number
	}
	return 0
}

// merged reports whether branch i has landed, preferring live remote state
// over the stack file, which only updates on the next sync.
func (m *Model) merged(i int) bool {
	if pr := m.prFor(i); pr != nil && pr.Merged {
		return true
	}
	return m.snap.Branches[i].Merged
}

// click selects the branch or item under the mouse, toggles a section or a
// workflow, and opens a PR when its number is clicked.
func (m *Model) click(x, y int) tea.Cmd {
	line := y - m.bodyTop() + m.scroll
	if y < m.bodyTop() || line < 0 {
		return nil
	}
	col := x - 1 // the panel's left border
	for i, r := range m.rows {
		if line < r.y || line >= r.y+r.height {
			continue
		}
		switch r.kind {
		case rowSection, rowWorkflow, rowGenerated:
			m.setCursor(i)
			m.expanded[r.key] = !m.expanded[r.key]
			m.rebuild()
		default:
			if !m.navigable(i) {
				return nil
			}
			m.setCursor(i)
			// The PR number starts the branch's second line.
			num := m.prNumber(r.branch)
			if r.kind == rowBranch && num != 0 && line == r.y+1 &&
				col < colContent+len(fmt.Sprintf("#%d", num)) {
				if url := m.prURL(r.branch); url != "" {
					return ui.OpenURL(url)
				}
			}
		}
		m.ensureVisible()
		return nil
	}
	return nil
}
