package ghst

import (
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/drew-council/gh-tuis/internal/demo/stackdemo"
	"github.com/drew-council/gh-tuis/internal/git"
	"github.com/drew-council/gh-tuis/internal/github"
	"github.com/drew-council/gh-tuis/internal/stack"
	"github.com/drew-council/gh-tuis/internal/ui/uitest"
)

// testNow is the tests' clock.
var testNow = time.Date(2026, 10, 29, 15, 0, 0, 0, time.UTC)

func testModel() Model {
	m := New(
		stack.NewSource(&git.Repo{}),
		Options{ReviewCmd: "tuicr -r {range}", ReviewPRCmd: "tuicr pr {pr}"},
	)
	m.now = func() time.Time { return testNow }
	m.width, m.height = 100, 40
	m.loadingLocal = false
	m.snap = &stack.Snapshot{
		Key:           "n:1",
		Index:         0,
		StackCount:    1,
		Trunk:         "main",
		CurrentBranch: "two",
		Branches: []stack.Branch{
			{
				Name:     "one",
				Parent:   "main",
				Head:     "h1",
				DiffBase: "b1",
				Merged:   true,
				PR:       &stack.PullRequestRef{Number: 1},
			},
			{
				Name:      "two",
				Parent:    "main",
				Head:      "h2",
				DiffBase:  "h1",
				IsCurrent: true,
				PR:        &stack.PullRequestRef{Number: 2, URL: "https://github.com/o/r/pull/2"},
				Files: []git.FileChange{
					{Path: "a.go", Status: "M", Additions: 3},
					{Path: "b.go", Status: "A", Additions: 9},
				},
				Commits:   []git.Commit{{SHA: "c2c2c2c2c2", Subject: "two"}},
				Additions: 12,
			},
			{
				Name:     "three",
				Parent:   "two",
				Head:     "h3",
				DiffBase: "h2",
				Files:    []git.FileChange{{Path: "c.go"}},
			},
			{Name: "four", Parent: "three", Head: "h4", DiffBase: "h3"},
		},
	}
	m.prs = map[string]*github.PR{"two": {
		Number: 2, URL: "https://github.com/o/r/pull/2", State: "OPEN", Title: "Second layer",
		Approvals: 1, Unresolved: 2, UnresolvedBots: 1,
		Checks: github.Rollup{State: github.CheckFailure, Workflows: []github.Workflow{
			{
				Name:   "ci",
				State:  github.CheckFailure,
				Checks: []github.Check{{Name: "test", State: github.CheckFailure}},
			},
		}},
	}}
	m.buildRows()
	m.restoreCursor("two")
	return m
}

func press(m Model, keys ...string) Model {
	for _, k := range keys {
		var msg tea.KeyPressMsg
		switch k {
		case "enter":
			msg = tea.KeyPressMsg{Code: tea.KeyEnter}
		case "esc":
			msg = tea.KeyPressMsg{Code: tea.KeyEscape}
		case "tab":
			msg = tea.KeyPressMsg{Code: tea.KeyTab}
		case "space":
			msg = tea.KeyPressMsg{Code: tea.KeySpace, Text: " "}
		case "ctrl+d":
			msg = tea.KeyPressMsg{Code: 'd', Mod: tea.ModCtrl}
		default:
			r := []rune(k)[0]
			msg = tea.KeyPressMsg{Code: r, Text: k}
		}
		next, _ := m.Update(msg)
		m = next.(Model)
	}
	return m
}

func hovered(t *testing.T, m Model) row {
	t.Helper()
	r, ok := m.hovered()
	if !ok {
		t.Fatal("nothing hovered")
	}
	return r
}

func onBranch(t *testing.T, m Model, name string) {
	t.Helper()
	r := hovered(t, m)
	if r.kind != rowBranch || m.snap.Branches[r.branch].Name != name {
		t.Fatalf("expected the cursor on branch %s, got %+v", name, r)
	}
}

// assertScreen compares m's screen to testdata/<test name>.golden; see
// [uitest.AssertScreen] for the marks that stand in for color.
func assertScreen(t *testing.T, m Model) {
	t.Helper()
	uitest.AssertScreen(t, m.st, m.render())
}

func TestRowsTopFirstWithMergedSeparator(t *testing.T) {
	m := testModel()
	var kinds []rowKind
	for _, r := range m.rows {
		kinds = append(kinds, r.kind)
	}
	want := []rowKind{
		rowBranch, rowSpacer, // four
		rowBranch, rowSection, rowSpacer, // three: files
		rowBranch, rowSection, rowSection, rowSection, rowSpacer, // two: files, commits, checks
		rowSeparator, rowBranch, // one (merged), on one line
		rowTrunk,
	}
	if len(kinds) != len(want) {
		t.Fatalf("rows = %v, want %v", kinds, want)
	}
	for i := range want {
		if kinds[i] != want[i] {
			t.Fatalf("rows = %v, want %v", kinds, want)
		}
	}
	onBranch(t, m, "two")
}

func TestJKMoveBetweenBranchesOnly(t *testing.T) {
	m := testModel()
	// Sections are not stops, and the merged branch below is skipped.
	m = press(m, "j")
	onBranch(t, m, "two")
	m = press(m, "k")
	onBranch(t, m, "three")
	m = press(m, "k", "k")
	onBranch(t, m, "four")
	m = press(m, "G")
	onBranch(t, m, "two")
	m = press(m, "g", "g")
	onBranch(t, m, "four")
	m = press(m, ".")
	onBranch(t, m, "two")
	// Open sections do not change what j and k stop on.
	m = press(m, "f", "C", "k")
	onBranch(t, m, "three")
	m = press(m, "j")
	onBranch(t, m, "two")
}

func TestDescendIntoItemsAndBack(t *testing.T) {
	section := func(m Model, name string, open bool) {
		t.Helper()
		if r := hovered(
			t,
			m,
		); r.kind != rowSection || r.section != name ||
			m.expanded[r.key] != open {
			t.Fatalf("expected the %s section, open %v, got %+v", name, open, r)
		}
	}
	// l goes one level in: onto the sections, then into one, opening it.
	m := press(testModel(), "l")
	section(m, secFiles, false)
	m = press(m, "l")
	if r := hovered(
		t,
		m,
	); r.kind != rowFile || r.file.Path != "a.go" ||
		!m.expanded[sectionKey("two", secFiles)] {
		t.Fatalf("l on the files should open them and go onto a.go, got %+v", r)
	}
	// j steps through the files and on to the next section, and stays on
	// the last item.
	m = press(m, "j", "j")
	section(m, secCommits, false)
	m = press(m, "j", "j")
	section(m, secChecks, false)
	// h goes one level out: from a file it closes the files and goes onto
	// them, then back to the branch.
	m = press(m, "k", "k", "h")
	section(m, secFiles, false)
	m = press(m, "h")
	onBranch(t, m, "two")
	// h on a branch closes all of its sections.
	m = press(m, "f", "C", "h")
	if m.branchExpanded("two") {
		t.Fatal("h on a branch should close its sections")
	}
	// Checks nest one level deeper, and h backs out the same way.
	m = press(m, "l", "j", "j", "l")
	if r := hovered(t, m); r.kind != rowWorkflow {
		t.Fatalf("l on the checks should go onto the workflow, got %+v", r)
	}
	m = press(m, "l", "j")
	if r := hovered(t, m); r.kind != rowCheck || r.check.Name != "test" {
		t.Fatalf("expected the failing check, got %+v", r)
	}
	m = press(m, "h")
	if r := hovered(t, m); r.kind != rowWorkflow || m.expanded[r.key] {
		t.Fatalf("h on a check should close the workflow and park on it, got %+v", r)
	}
	m = press(m, "h")
	section(m, secChecks, false)
	m = press(m, "h")
	onBranch(t, m, "two")
	// Closing the section from inside puts the cursor on the section.
	m = press(m, "l", "j", "j", "l", "x")
	section(m, secChecks, false)
	// J and K leave the items for the neighbouring branches.
	m = press(m, "K")
	onBranch(t, m, "three")
}

func TestCursorSurvivesReload(t *testing.T) {
	m := press(testModel(), "f", "l", "j")
	before := hovered(t, m)
	m.buildRows()
	m.restoreCursor("")
	if after := hovered(t, m); after.key != before.key {
		t.Fatalf("cursor moved from %q to %q", before.key, after.key)
	}
}

func TestSelectionHelpersUseStackOrderAndDedupe(t *testing.T) {
	m := testModel()
	m.snap.Branches[2].Files = []git.FileChange{{Path: "a.go"}, {Path: "c.go"}}
	m = press(m, "space", "K", "space")

	if got := m.selectedBranches(); !slices.Equal(got, []int{1, 2}) {
		t.Fatalf("selected branches = %v, want [1 2]", got)
	}
	if got := strings.Join(m.selectedBranchNames(), "\n"); got != "two\nthree" {
		t.Fatalf("selected names = %q", got)
	}
	if got := strings.Join(m.selectedFilePaths(), "\n"); got != "a.go\nb.go\nc.go" {
		t.Fatalf("selected file paths = %q", got)
	}

	// With nothing selected, the helpers stay empty so commands fall back to
	// the hovered branch or item.
	m = testModel()
	if got := m.selectedBranches(); len(got) != 0 {
		t.Fatalf("selected branches without a selection = %v", got)
	}
}

func TestReviewRangeSpansSelection(t *testing.T) {
	m := press(testModel(), "K", "v", "J")
	sel := m.reviewSelection()
	if len(sel) != 2 || sel[0] != 1 || sel[1] != 2 {
		t.Fatalf("selection = %v, want [1 2]", sel)
	}
	rng, gap, err := m.reviewRange(sel)
	if err != nil || gap || rng != "h1..h3" {
		t.Fatalf("range = %q gap=%v err=%v, want h1..h3", rng, gap, err)
	}

	// Marks on the top and bottom branches are not contiguous.
	m = press(testModel(), "esc", "K", "K", "space", "J", "space")
	sel = m.reviewSelection()
	if _, gap, _ := m.reviewRange(sel); len(sel) != 2 || !gap {
		t.Fatalf("selection = %v gap=%v, want two non-contiguous branches", sel, gap)
	}
}

func TestReviewSingleBranchWithPR(t *testing.T) {
	cases := []struct {
		name string
		keys []string
		edit func(*Model)
		want string
	}{
		{"ready PR", nil, nil, "tuicr pr 2"},
		{"draft PR", nil, func(m *Model) { m.prs["two"].IsDraft = true }, "tuicr pr 2"},
		{"stack file only", nil, func(m *Model) { delete(m.prs, "two") }, "tuicr pr 2"},
		{"closed PR", nil, func(m *Model) { m.prs["two"].State = "CLOSED" }, "tuicr -r h1..h2"},
		{"no PR", []string{"K"}, nil, "tuicr -r h2..h3"},
		{"several branches", []string{"v", "K"}, nil, "tuicr -r h1..h3"},
		{"disabled", nil, func(m *Model) { m.opts.ReviewPRCmd = "" }, "tuicr -r h1..h2"},
	}
	for _, c := range cases {
		m := press(testModel(), c.keys...)
		if c.edit != nil {
			c.edit(&m)
		}
		got, _, err := m.reviewCommand(m.reviewSelection())
		if err != nil || got != c.want {
			t.Errorf("%s: command = %q err=%v, want %q", c.name, got, err, c.want)
		}
	}
}

func TestReviewURL(t *testing.T) {
	cases := []struct {
		name      string
		keys      []string
		edit      func(*Model)
		url, what string
	}{
		{"open PR", nil, nil, "https://github.com/o/r/pull/2/files", "#2"},
		{
			"no PR",
			[]string{"K"},
			nil,
			"https://github.com/acme/auth-service/compare/two...three",
			"three",
		},
		{
			"several branches",
			[]string{"v", "K"},
			nil,
			"https://github.com/acme/auth-service/compare/main...three", "two..three",
		},
		{"not connected", []string{"K"}, func(m *Model) { m.gh = nil }, "", "three"},
	}
	for _, c := range cases {
		m := press(testModel(), c.keys...)
		m.gh = &stackdemo.Remote{}
		if c.edit != nil {
			c.edit(&m)
		}
		url, what := m.reviewURL(m.reviewSelection())
		if url != c.url || what != c.what {
			t.Errorf("%s: reviewURL = %q, %q, want %q, %q", c.name, url, what, c.url, c.what)
		}
	}
}

// Without the review command, and without a page on GitHub, nothing opens.
func TestReviewWithoutToolOrPage(t *testing.T) {
	m := press(testModel(), "K")
	m.opts.Reviews.Installed = func(string) bool { return false }
	(&m).startReview()
	if !m.flashErr ||
		!strings.Contains(m.flash, "tuicr not found, and no page on GitHub for three") {
		t.Fatalf("flash %q", m.flash)
	}
}

// GitHub needs no local refs, so a range missing locally still opens there.
func TestReviewInBrowserWithoutLocalRange(t *testing.T) {
	m := press(testModel(), "K")
	m.gh = &stackdemo.Remote{}
	m.snap.Branches[2].Head = ""
	m.opts.Reviews.Browser = true
	if cmd := (&m).startReview(); cmd == nil || m.flashErr {
		t.Fatalf("flash %q", m.flash)
	}
	m.opts.Reviews.Browser = false
	m.opts.Reviews.Installed = func(string) bool { return true }
	(&m).startReview()
	if !m.flashErr || !strings.Contains(m.flash, "not available locally") {
		t.Fatalf("flash %q", m.flash)
	}
}

func TestHeaderNotesGetTheirOwnLine(t *testing.T) {
	m := testModel()
	if n := len(m.headerLines()); n != 0 {
		t.Fatalf("plain header should be empty, got %d lines", n)
	}
	m.snap.Rebasing, m.snap.Dirty = true, true
	lines := m.headerLines()
	if len(lines) != 1 {
		t.Fatalf("header with notes should be one line, got %d", len(lines))
	}
	if got := strings.TrimSpace(ansi.Strip(
		lines[0],
	)); got != "rebase in progress  rc continue · ra abort · uncommitted changes" {
		t.Fatalf("notes line = %q", got)
	}
	if title, _ := m.stackTitle(); strings.Contains(ansi.Strip(title), "rebase") {
		t.Fatal("panel title should not carry the rebase note")
	}
}

func TestOpsRequireCheckedOutStack(t *testing.T) {
	m := testModel()
	m.snap.CurrentBranch = "main"
	m = press(m, "p")
	if m.op != nil || !m.flashErr {
		t.Fatal("push should refuse while the stack is not checked out")
	}
}

func TestOpsQueueBehindRunningOp(t *testing.T) {
	m := testModel()
	m.op = &opState{title: "sync"}
	m = press(m, "p", "r", "r")
	if len(m.queue) != 2 || m.queue[0].title != "push" || m.queue[1].title != "rebase" {
		t.Fatalf("queue = %+v, want push then rebase", m.queue)
	}
	if m.flashErr || m.flash != "queued rebase" {
		t.Fatalf("flash = %q, want queued rebase", m.flash)
	}
	if got := ansi.Strip(m.outputLines()[0]); !strings.Contains(got, "2 queued") {
		t.Fatalf("output title = %q, want the queue length", got)
	}

	// A failure drops the rest of the queue.
	next, _ := m.finishOp(opDoneMsg{title: "sync", err: errors.New("exit status 1"), exitCode: 1})
	m = next.(Model)
	if m.op != nil || len(m.queue) != 0 {
		t.Fatalf("failed op should clear the queue, op %v queue %+v", m.op, m.queue)
	}

	// Success starts the next queued op with its command shown.
	m.op = &opState{title: "sync"}
	m.queue = []pendingOp{{title: "true", name: "true"}, {title: "push", name: "gh"}}
	next, _ = m.finishOp(opDoneMsg{title: "sync"})
	m = next.(Model)
	if m.op == nil || m.op.title != "true" || m.outputState != opRunning {
		t.Fatalf("next op should start, op %+v", m.op)
	}
	if len(m.output) != 1 || m.output[0] != "$ true " || len(m.queue) != 1 {
		t.Fatalf("output %q queue %+v", m.output, m.queue)
	}
}

func TestQueuedStackOpsCheckCheckoutWhenStarting(t *testing.T) {
	m := testModel()
	m.snap.CurrentBranch = "main"
	m.op = &opState{title: "checkout"}
	m = press(m, "p")
	if len(m.queue) != 1 || m.flashErr {
		t.Fatalf("push should queue behind a running op, flash %q", m.flash)
	}

	// Nothing from the stack got checked out, so push refuses to start.
	m.queue[0].stack = []string{"not-a-branch"}
	m.queue = append(m.queue, pendingOp{title: "sync"})
	next, _ := m.finishOp(opDoneMsg{title: "checkout"})
	m = next.(Model)
	if m.op != nil || len(m.queue) != 0 || !m.flashErr {
		t.Fatalf("push should refuse and drop the queue, op %+v flash %q", m.op, m.flash)
	}

	m.op = &opState{title: "checkout"}
	m.queue = []pendingOp{{title: "true", name: "true", stack: []string{m.local.CurrentBranch()}}}
	next, _ = m.finishOp(opDoneMsg{title: "checkout"})
	if m = next.(Model); m.op == nil || m.op.title != "true" {
		t.Fatalf("op on the checked out stack should start, op %+v", m.op)
	}
}

func TestDraftToggleFlipsBothWays(t *testing.T) {
	cases := []struct {
		nums       []string
		undo       bool
		title, cmd string
	}{
		{[]string{"2"}, false, "ready #2", "gh pr ready 2"},
		{[]string{"2"}, true, "draft #2", "gh pr ready 2 --undo"},
		{
			[]string{"2", "3"},
			false, "ready 2 PRs",
			`sh -c for n; do gh pr ready "$n" || exit; done sh 2 3`,
		},
		{
			[]string{"2", "3"},
			true, "draft 2 PRs",
			`sh -c for n; do gh pr ready "$n" --undo || exit; done sh 2 3`,
		},
	}
	for _, c := range cases {
		title, name, args := draftToggle(c.nums, c.undo)
		if cmd := name + " " + strings.Join(args, " "); title != c.title || cmd != c.cmd {
			t.Errorf(
				"draftToggle(%v, %v) = %q %q, want %q %q",
				c.nums,
				c.undo,
				title,
				cmd,
				c.title,
				c.cmd,
			)
		}
	}
}

func TestDraftToggleRefusals(t *testing.T) {
	m := press(testModel(), "K", "D")
	if m.op != nil || m.flash != "no pull request for three" {
		t.Fatalf("branch without a PR should refuse, flash %q", m.flash)
	}
	m = testModel()
	m.prs["two"].State = "CLOSED"
	m = press(m, "D")
	if m.op != nil || m.flash != "#2 is closed" {
		t.Fatalf("closed PR should refuse, flash %q", m.flash)
	}
}

func TestRenderLayout(t *testing.T) {
	m := press(testModel(), "f", "x", "l", "j")
	assertScreen(t, m)
}

func TestGeneratedFilesGroupedAndCollapsible(t *testing.T) {
	m := testModel()
	m.snap.Branches[1].Files = []git.FileChange{
		{Path: "a.pb.go", Status: "M", Binary: true, Generated: true},
		{Path: "a.go", Status: "M", Additions: 3},
		{Path: "b_gen.go", Status: "A", Additions: 100, Generated: true},
		{Path: "b.go", Status: "A", Additions: 9},
	}
	m.buildRows()

	// Opening files shows only non-generated files in the count and at the
	// top level, with generated files collapsed into a subgroup below them.
	m = press(m, "f", "l", "j", "j", "j")
	if r := hovered(t, m); r.kind != rowGenerated || r.count != 2 {
		t.Fatalf("expected collapsed generated group of 2, got %+v", r)
	}

	// l opens the generated subgroup and goes onto its first file.
	m = press(m, "l")
	if r := hovered(t, m); r.kind != rowFile || r.file.Path != "a.pb.go" {
		t.Fatalf("expected first generated file, got %+v", r)
	}

	assertScreen(t, m)

	// h on a generated file closes the generated subgroup and parks on it;
	// h again closes the files.
	m = press(m, "h")
	if r := hovered(t, m); r.kind != rowGenerated || m.expanded[r.key] {
		t.Fatalf("h on generated file should collapse subgroup and park on it, got %+v", r)
	}
	m = press(m, "h")
	if r := hovered(t, m); r.kind != rowSection || r.section != secFiles || m.expanded[r.key] {
		t.Fatalf("h on the generated group should close the files, got %+v", r)
	}
}

func TestCachedPRsShowUntilGitHubAnswers(t *testing.T) {
	m := testModel()
	live := m.prs
	m.prs = map[string]*github.PR{}
	m.loadingRemote = true
	at := testNow.Add(-5 * time.Minute)
	next, _ := m.Update(cachedLoadedMsg{
		stack: m.snap.Key,
		prs:   map[string]*github.PR{"two": {Number: 2, State: "OPEN", Title: "Cached title"}},
		at:    at,
	})
	m = next.(Model)
	header := ansi.Strip(m.render())
	if m.prs["two"].Title != "Cached title" || !strings.Contains(header, "cached 5m ago") {
		t.Fatalf("cached PRs should show, header %q", header)
	}

	next, _ = m.Update(remoteLoadedMsg{prs: live, at: testNow})
	m = next.(Model)
	header = ansi.Strip(m.render())
	if m.prs["two"].Title != "Second layer" || strings.Contains(header, "cached") {
		t.Fatalf("GitHub's answer should replace the cache, header %q", header)
	}

	// A cache read that finishes after GitHub answered changes nothing.
	next, _ = m.Update(cachedLoadedMsg{
		stack: m.snap.Key,
		prs:   map[string]*github.PR{"two": {Number: 2, Title: "Cached title"}},
		at:    at,
	})
	if m = next.(Model); m.prs["two"].Title != "Second layer" {
		t.Fatal("a late cache read should not replace live PRs")
	}
}

func TestGHStackMismatchNote(t *testing.T) {
	m := testModel()
	m = update(m, ghStackMsg{check: stack.GHStack{Expected: "0.2.1", Installed: "0.2.4"}})
	if n := len(m.headerLines()); n != 0 {
		t.Fatalf("a patch difference should add no note, got %d lines", n)
	}
	m = update(m, ghStackMsg{check: stack.GHStack{Expected: "0.2.1", Installed: "0.3.0"}})
	lines := m.headerLines()
	if len(lines) != 1 {
		t.Fatalf("mismatch should add one line, got %d", len(lines))
	}
	if got := strings.TrimSpace(
		ansi.Strip(lines[0]),
	); got != "gh stack 0.3.0 installed; ghst expects 0.2.x" {
		t.Fatalf("note = %q", got)
	}
	// The note stays when the stack reloads or a flash comes and goes.
	m = update(m, localLoadedMsg{snap: m.snap})
	m = update(m, clearFlashMsg{seq: m.flashSeq})
	if len(m.headerLines()) != 1 {
		t.Fatal("note should persist")
	}
}

// The demo's gh stack matches, so its screens carry no note.
func TestDemoGHStackMatches(t *testing.T) {
	m := demoModel(t, 80, 30)
	msg := m.checkGHStack()()
	if m = update(m, msg); m.ghStackWarning != "" {
		t.Fatalf("demo warned %q", m.ghStackWarning)
	}
}
