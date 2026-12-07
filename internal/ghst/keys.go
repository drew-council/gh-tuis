package ghst

import (
	"fmt"
	"os"
	"strings"

	tea "charm.land/bubbletea/v2"

	"github.com/drew-council/gh-tuis/internal/ui"
)

type promptKind int

const (
	promptAdd promptKind = iota
	promptCommand
)

type confirmState struct {
	text string
	// keys are key and label pairs, shown as hints under text.
	keys    []string
	actions map[string]func(*Model) tea.Cmd
	// cancel runs when the key is not one of the actions. A wizard uses it to
	// move on to the next step; nil cancels.
	cancel func(*Model) tea.Cmd
}

// Stack operations mirror the aliases of the gs wrapper (p push, s sync, P
// sync --prune, r rebase, c checkout, a add, m modify, u unstack), with
// R taking the place of `gs review`.
var helpSections = []ui.HelpSection{
	{Title: "navigate", Keys: [][2]string{
		{"j/k ↓/↑", "prev/next branch"},
		{"J/K", "prev/next branch (from inside)"},
		{"gg/G", "top/bottom"},
		{"ctrl+d/u", "half page"},
		{".", "current branch"},
		{"[ ]", "prev/next stack"},
	}},
	{Title: "expand", Keys: [][2]string{
		{"l → enter", "one level in, opening it"},
		{"h ←", "one level out, closing it"},
		{"f", "files"},
		{"C", "commits"},
		{"x", "CI checks"},
		{"z / Z", "toggle branch / collapse all"},
	}},
	{Title: "branch or item", Keys: [][2]string{
		{"o", "open PR(s) / item in browser"},
		{"y", "copy name(s) / path / sha / url"},
		{"Y", "copy changed file paths"},
		{"e", "edit file in $EDITOR"},
		{"c", "checkout branch"},
		{"M", "merge PR (and below)"},
		{"D", "toggle PR(s) draft / ready (selection or hovered)"},
		{"A", "ask reviewers (selection or hovered, draft or ready)"},
	}},
	{Title: "stack", Keys: [][2]string{
		{"p", "push"},
		{"s", "sync"},
		{"P", "sync --prune"},
		{"S", "submit --auto"},
		{"rr ru rd", "rebase all/upstack/downstack"},
		{"rc ra", "rebase continue/abort"},
		{"a", "add branch"},
		{"m", "modify (interactive)"},
		{"u", "unstack"},
		{":", "run gh stack …"},
	}},
	{Title: "review", Keys: [][2]string{
		{"space", "mark branch"},
		{"v", "visual range"},
		{"R", "review selection in tuicr (one branch: its PR)"},
	}},
	{Title: "symbols", Keys: [][2]string{
		{"● ○", "checked out / other branch"},
		{"◆ ◇", "selected: checked out / other"},
		{"◎ ✓", "in merge queue / merged"},
		{"┊", "needs a rebase onto its parent"},
		{"✓ ✗ ●", "checks passed / failed / running"},
		{"M A D R", "file modified / added / deleted / renamed"},
		{"N bot", "unresolved threads started by bots"},
	}},
	{Title: "other", Keys: [][2]string{
		{"ctrl+r", "refresh now"},
		{"!", "toggle output"},
		{"esc", "clear / close"},
		{"ctrl+c", "cancel running op and queue / quit"},
		{"?", "help"},
		{"q", "quit"},
	}},
}

func (m Model) handleKey(msg tea.KeyPressMsg) (tea.Model, tea.Cmd) {
	key := msg.String()
	if m.mode == modeReviewers {
		return m.handlePickerKey(msg)
	}
	if key == "ctrl+c" {
		if m.cancelOp() {
			return m, m.setFlash("cancelling "+m.op.title+"…", false)
		}
		return m, tea.Quit
	}

	switch m.mode {
	case modeHelp:
		half := max(1, m.bodyHeight()/2)
		switch key {
		case "j", "down":
			m.helpScroll++
		case "k", "up":
			m.helpScroll--
		case "ctrl+d":
			m.helpScroll += half
		case "ctrl+u":
			m.helpScroll -= half
		case "g":
			m.helpScroll = 0
		case "G":
			m.helpScroll = len(m.helpLines())
		default:
			m.mode = modeNormal
			return m, nil
		}
		m.helpScroll = m.helpTop(len(m.helpLines()), m.bodyHeight())
		return m, nil
	case modePrompt:
		return m.handlePromptKey(msg)
	case modeConfirm:
		c := m.confirm
		m.mode, m.confirm = modeNormal, nil
		if act, ok := c.actions[key]; ok {
			return m, act(&m)
		}
		if c.cancel != nil {
			return m, c.cancel(&m)
		}
		return m, m.setNote("cancelled")
	}

	if m.pendingKey != "" {
		prefix := m.pendingKey
		m.pendingKey = ""
		return m.handleChord(prefix, key)
	}

	var cmd tea.Cmd
	switch key {
	case "q":
		return m, tea.Quit
	case "?":
		m.mode, m.helpScroll = modeHelp, 0
	case "esc":
		switch {
		case m.visual || len(m.marks) > 0:
			m.visual = false
			m.marks = map[string]bool{}
		case m.showOutput:
			m.showOutput = false
		default:
			m.flash = ""
		}

	// navigation
	case "j", "down":
		m.moveCursor(1)
	case "k", "up":
		m.moveCursor(-1)
	case "J", "shift+down":
		m.jumpBranch(1)
	case "K", "shift+up":
		m.jumpBranch(-1)
	case "G", "end":
		m.lastBranch()
	case "home":
		m.firstBranch()
	case "ctrl+d", "pgdown":
		m.pageBranch(max(1, m.bodyHeight()/2))
	case "ctrl+u", "pgup":
		m.pageBranch(-max(1, m.bodyHeight()/2))
	case ".":
		if m.snap != nil {
			if i := m.branchRow(m.snap.IndexOf(m.snap.CurrentBranch)); i >= 0 {
				m.setCursor(i)
			}
		}
	case "[", "]":
		cmd = m.cycleStack(key)
	case "g", "r":
		m.pendingKey = key

	// expansion
	case "l", "right", "enter", "tab":
		cmd = m.expand(key == "enter" || key == "tab")
	case "h", "left":
		m.collapse()
	case "f":
		m.toggleSection(secFiles)
	case "C":
		m.toggleSection(secCommits)
	case "x":
		m.toggleSection(secChecks)
	case "z":
		m.toggleBranch()
	case "Z":
		m.expanded = map[string]bool{}
		m.rebuild()

	// hovered item
	case "o":
		cmd = m.openHovered()
	case "y":
		cmd = m.yankHovered()
	case "Y":
		cmd = m.yankFiles()
	case "e":
		cmd = m.editHovered()
	case "c":
		cmd = m.checkoutHovered()
	case "M":
		cmd = m.confirmMerge()
	case "D":
		cmd = m.toggleDraft()
	case "A":
		cmd = m.askReviewers()

	// stack operations
	case "p":
		cmd = m.stackOp("push", "push")
	case "s":
		cmd = m.stackOp("sync", "sync")
	case "P":
		cmd = m.stackOp("sync --prune", "sync", "--prune")
	case "S":
		cmd = m.stackOp("submit", "submit", "--auto")
	case "a":
		if m.stackReady() {
			cmd = m.openPrompt(promptAdd, "")
		} else {
			cmd = m.notCurrentFlash()
		}
	case "m":
		cmd = m.onStack(pendingOp{
			title: "modify", what: "modify", name: "gh", args: []string{"stack", "modify"},
			interactive: true,
		})
	case "u":
		cmd = m.confirmUnstack()
	case ":":
		cmd = m.openPrompt(promptCommand, "")

	// review
	case "space", " ":
		m.toggleMark()
	case "v":
		m.toggleVisual()
	case "R":
		cmd = m.startReview()

	case "ctrl+r":
		cmd = tea.Batch(m.requestLocal(), m.requestRemote(), m.setFlash("refreshing…", false))
	case "!":
		m.showOutput = !m.showOutput
	}
	m.ensureVisible()
	return m, cmd
}

func (m Model) handleChord(prefix, key string) (tea.Model, tea.Cmd) {
	var cmd tea.Cmd
	switch prefix + key {
	case "gg":
		m.firstBranch()
	case "rr":
		cmd = m.stackOp("rebase", "rebase")
	case "ru":
		cmd = m.stackOp("rebase --upstack", "rebase", "--upstack")
	case "rd":
		cmd = m.stackOp("rebase --downstack", "rebase", "--downstack")
	case "rc":
		cmd = m.stackOp("rebase --continue", "rebase", "--continue")
	case "ra":
		cmd = m.stackOp("rebase --abort", "rebase", "--abort")
	}
	m.ensureVisible()
	return m, cmd
}

// requireCurrentStack reports whether the shown stack is the checked out one.
// gh stack operates on the stack of the checked out branch, so running an
// operation while viewing another stack would act on the wrong one.
func (m *Model) requireCurrentStack() bool {
	return m.snap != nil && m.snap.HasBranch(m.snap.CurrentBranch)
}

// stackReady reports whether a stack op may be queued: the shown stack is
// checked out, or an op is running that may check it out first. Queued ops
// check again when they start.
func (m *Model) stackReady() bool {
	return m.op != nil || m.requireCurrentStack()
}

func (m *Model) notCurrentFlash() tea.Cmd {
	return m.setFlash("this stack is not checked out: press c on one of its branches first", true)
}

func (m *Model) stackOp(title string, args ...string) tea.Cmd {
	// Continue and abort must work mid-rebase, while HEAD is detached.
	resuming := len(args) > 1 && (args[1] == "--continue" || args[1] == "--abort")
	p := pendingOp{title: title, name: "gh", args: append([]string{"stack"}, args...)}
	if resuming {
		return m.enqueue(p)
	}
	return m.onStack(p)
}

// onStack queues p to run on the shown stack, which must be checked out when
// p starts.
func (m *Model) onStack(p pendingOp) tea.Cmd {
	if m.snap == nil || !m.stackReady() {
		return m.notCurrentFlash()
	}
	p.stack = []string{}
	for _, b := range m.snap.Branches {
		p.stack = append(p.stack, b.Name)
	}
	return m.enqueue(p)
}

func (m *Model) cycleStack(key string) tea.Cmd {
	if m.snap == nil || m.snap.StackCount < 2 {
		return m.setFlash("only one stack in this repository", false)
	}
	delta := 1
	if key == "[" {
		delta = -1
	}
	next := (m.snap.Index + delta + m.snap.StackCount) % m.snap.StackCount
	refs, err := m.local.Stacks()
	if err != nil || next >= len(refs) {
		return m.setFlash("reading stack file failed", true)
	}
	m.pinned = refs[next].Key
	m.pinnedCurrent = m.snap.CurrentBranch
	return m.requestLocal()
}

// --- expansion ---

func (m *Model) rebuild() {
	fallback := ""
	if bi := m.hoveredBranch(); bi >= 0 {
		fallback = m.snap.Branches[bi].Name
	}
	m.buildRows()
	m.restoreCursor(fallback)
}

// expand is l and enter, and goes one level in. On a branch it moves onto the
// branch's first section. On a section, workflow, or generated group it opens
// it and moves onto its first entry. Enter on any other item opens it.
func (m *Model) expand(enter bool) tea.Cmd {
	r, ok := m.hovered()
	if !ok {
		return nil
	}
	switch r.kind {
	case rowBranch:
		if i := m.cursor + 1; i < len(m.rows) && m.rows[i].kind == rowSection {
			m.setCursor(i)
		}
	case rowSection, rowWorkflow, rowGenerated:
		m.expanded[r.key] = true
		m.rebuild()
		if i := m.cursor + 1; i < len(m.rows) && m.rows[i].item() &&
			m.parentKey(m.rows[i]) == r.key {
			m.setCursor(i)
		}
	default:
		if enter {
			return m.openHovered()
		}
	}
	return nil
}

// collapse is h, and goes one level out, the reverse of expand. From an entry
// it closes the group the entry is in and moves onto it, and from a section
// it goes back to the branch. An open group under the cursor closes first. On
// a branch it closes every section.
func (m *Model) collapse() {
	r, ok := m.hovered()
	if !ok {
		return
	}
	switch {
	case r.kind == rowBranch:
		m.setBranchExpanded(m.snap.Branches[r.branch].Name, false)
	case (r.kind == rowSection || r.kind == rowWorkflow || r.kind == rowGenerated) &&
		m.expanded[r.key]:
		m.expanded[r.key] = false
	default:
		parent := m.parentKey(r)
		if r.kind != rowSection {
			m.expanded[parent] = false
		}
		m.cursorKey = parent
	}
	m.rebuild()
}

// parentKey is the key of the row one level above item r.
func (m *Model) parentKey(r row) string {
	name := m.snap.Branches[r.branch].Name
	switch {
	case r.kind == rowCheck:
		return workflowKey(name, r.workflow.Name)
	case r.kind == rowFile && r.file.Generated:
		return generatedKey(name)
	case r.kind == rowSection:
		return branchKey(name)
	}
	return sectionKey(name, sectionOf(r))
}

func (m *Model) toggleSection(section string) {
	bi := m.hoveredBranch()
	if bi < 0 {
		return
	}
	name := m.snap.Branches[bi].Name
	k := sectionKey(name, section)
	m.expanded[k] = !m.expanded[k]
	// Closing the section the cursor is inside puts it on the section.
	if r, _ := m.hovered(); !m.expanded[k] && sectionOf(r) == section {
		m.cursorKey = k
	}
	m.rebuild()
}

func sectionOf(r row) string {
	switch r.kind {
	case rowSection:
		return r.section
	case rowFile, rowGenerated:
		return secFiles
	case rowCommit:
		return secCommits
	case rowWorkflow, rowCheck:
		return secChecks
	}
	return ""
}

func (m *Model) toggleBranch() {
	bi := m.hoveredBranch()
	if bi < 0 {
		return
	}
	name := m.snap.Branches[bi].Name
	open := !m.branchExpanded(name)
	m.setBranchExpanded(name, open)
	if !open {
		m.cursorKey = branchKey(name)
	}
	m.rebuild()
}

func (m *Model) branchExpanded(name string) bool {
	for _, s := range []string{secFiles, secCommits, secChecks} {
		if m.expanded[sectionKey(name, s)] {
			return true
		}
	}
	return false
}

func (m *Model) setBranchExpanded(name string, open bool) {
	for _, s := range []string{secFiles, secCommits, secChecks} {
		m.expanded[sectionKey(name, s)] = open
	}
}

// --- selection for review ---

func (m *Model) toggleMark() {
	bi := m.hoveredBranch()
	if bi < 0 {
		return
	}
	name := m.snap.Branches[bi].Name
	if m.marks[name] {
		delete(m.marks, name)
	} else {
		m.marks[name] = true
	}
	m.jumpBranch(1)
}

func (m *Model) clearSelection() {
	m.marks = map[string]bool{}
	m.visual = false
}

func (m *Model) toggleVisual() {
	if m.visual {
		// Leaving visual mode keeps the range as marks, like vim's gv-able
		// selection, so it can be extended with space.
		for i, b := range m.snap.Branches {
			if m.isSelected(i, b.Name) {
				m.marks[b.Name] = true
			}
		}
		m.visual = false
		return
	}
	bi := m.hoveredBranch()
	if bi < 0 {
		return
	}
	m.visual = true
	m.anchor = m.snap.Branches[bi].Name
}

// --- hovered item actions ---

func (m *Model) openHovered() tea.Cmd {
	if sel := m.selectedBranches(); len(sel) > 0 {
		return m.openSelected(sel)
	}
	r, ok := m.hovered()
	if !ok || r.branch < 0 {
		return nil
	}
	pr := m.prURL(r.branch)
	var url string
	switch r.kind {
	case rowBranch:
		url = pr
	case rowSection:
		if pr != "" {
			url = pr + "/" + r.section
		}
	case rowFile:
		if pr != "" {
			url = pr + "/files" + fileAnchor(r.file.Path)
		}
	case rowCommit:
		if pr != "" {
			url = pr + "/commits/" + r.commit.SHA
		} else if m.gh != nil {
			url = fmt.Sprintf(
				"https://%s/%s/%s/commit/%s",
				m.gh.Repository().Host,
				m.gh.Repository().Owner,
				m.gh.Repository().Name,
				r.commit.SHA,
			)
		}
	case rowWorkflow:
		url = r.workflow.URL
	case rowCheck:
		url = r.check.URL
	}
	if url == "" {
		return m.setFlash("no pull request for "+m.snap.Branches[r.branch].Name, true)
	}
	return ui.OpenURL(url)
}

// openSelected opens the PR of every selected branch that has one.
func (m *Model) openSelected(sel []int) tea.Cmd {
	var urls, labels []string
	skipped := 0
	for _, i := range sel {
		url := m.prURL(i)
		if url == "" {
			skipped++
			continue
		}
		urls = append(urls, url)
		label := m.snap.Branches[i].Name
		if n := m.prNumber(i); n > 0 {
			label = fmt.Sprintf("#%d", n)
		}
		labels = append(labels, label)
	}
	if len(urls) == 0 {
		if len(sel) == 1 {
			return m.setFlash("no pull request for "+m.snap.Branches[sel[0]].Name, true)
		}
		return m.setFlash("no pull requests in the selection", true)
	}
	what := "opened " + strings.Join(labels, ", ")
	if skipped > 0 {
		what += fmt.Sprintf(" · %d without a PR", skipped)
	}
	return ui.OpenURLs(urls, what)
}

func (m *Model) yankHovered() tea.Cmd {
	if names := m.selectedBranchNames(); len(names) > 0 {
		if len(names) == 1 {
			return ui.Copy(names[0], names[0])
		}
		return ui.Copy(
			strings.Join(names, "\n"),
			fmt.Sprintf("%d branch names", len(names)),
		)
	}
	r, ok := m.hovered()
	if !ok || r.branch < 0 {
		return nil
	}
	b := m.snap.Branches[r.branch]
	switch r.kind {
	case rowBranch, rowSection:
		return ui.Copy(b.Name, b.Name)
	case rowFile:
		return ui.Copy(r.file.Path, r.file.Path)
	case rowCommit:
		return ui.Copy(r.commit.SHA, r.commit.SHA[:min(7, len(r.commit.SHA))])
	case rowWorkflow:
		return ui.Copy(r.workflow.URL, r.workflow.Name+" URL")
	case rowCheck:
		return ui.Copy(r.check.URL, r.check.Name+" URL")
	}
	return nil
}

func (m *Model) yankFiles() tea.Cmd {
	if len(m.selectedBranches()) > 0 {
		paths := m.selectedFilePaths()
		if len(paths) == 0 {
			return m.setFlash("no files changed in the selection", true)
		}
		return ui.Copy(
			strings.Join(paths, "\n"),
			fmt.Sprintf("%d file paths", len(paths)),
		)
	}
	r, ok := m.hovered()
	if !ok || r.branch < 0 {
		return nil
	}
	b := m.snap.Branches[r.branch]
	if len(b.Files) == 0 {
		return m.setFlash("no files changed on "+b.Name, true)
	}
	var paths []string
	for _, f := range b.Files {
		paths = append(paths, f.Path)
	}
	return ui.Copy(strings.Join(paths, "\n"), fmt.Sprintf("%d file paths", len(paths)))
}

func (m *Model) editHovered() tea.Cmd {
	r, ok := m.hovered()
	if !ok || r.kind != rowFile {
		return m.setFlash("hover a file to edit it", true)
	}
	if r.file.Status == "D" {
		return m.setFlash(r.file.Path+" was deleted", true)
	}
	editor := os.Getenv("VISUAL")
	if editor == "" {
		editor = os.Getenv("EDITOR")
	}
	if editor == "" {
		editor = "vi"
	}
	return m.runInteractive("edit "+r.file.Path, "", "sh", "-c", editor+` "$1"`, "sh", r.file.Path)
}

func (m *Model) checkoutHovered() tea.Cmd {
	r, ok := m.hovered()
	if !ok || r.branch < 0 {
		return nil
	}
	b := m.snap.Branches[r.branch]
	if b.IsCurrent {
		return m.setFlash(b.Name+" is already checked out", false)
	}
	return m.runQuietOp("checkout "+b.Name, "git", "checkout", b.Name)
}

func (m *Model) confirmMerge() tea.Cmd {
	r, ok := m.hovered()
	if !ok || r.branch < 0 {
		return nil
	}
	n := m.prNumber(r.branch)
	if n == 0 {
		return m.setFlash("no pull request to merge", true)
	}
	if m.merged(r.branch) {
		return m.setFlash(fmt.Sprintf("#%d is already merged", n), true)
	}
	below := 0
	for i := 0; i < r.branch; i++ {
		if !m.merged(i) {
			below++
		}
	}
	text := fmt.Sprintf("merge #%d", n)
	if below > 0 {
		text += " and " + ui.Plural(below, "PR", "PRs") + " below it"
	}
	title := fmt.Sprintf("merge #%d", n)
	merge := func(flags ...string) func(*Model) tea.Cmd {
		return func(m *Model) tea.Cmd {
			args := append([]string{"stack", "merge", fmt.Sprint(n), "--yes"}, flags...)
			return m.runOp(title, "gh", args...)
		}
	}
	m.mode = modeConfirm
	m.confirm = &confirmState{
		text: text + "?",
		keys: []string{
			"y", "last-used method", "s", "squash", "m", "merge commit", "r", "rebase", "n", "no",
		},
		actions: map[string]func(*Model) tea.Cmd{
			"y": merge(),
			"s": merge("--squash"),
			"m": merge("--merge"),
			"r": merge("--rebase"),
		},
	}
	return nil
}

// toggleDraft walks the open PRs in the review selection (marks, visual
// range, or the hovered branch) one at a time. Drafts are marked ready for
// review; when the selection has none, each ready PR is confirmed and
// converted back to a draft. When a draft has nobody asked to review it in
// person, only teams, a picker asks who should review it first. It needs live
// PR data, since the stack file does not record draft or review state.
func (m *Model) toggleDraft() tea.Cmd {
	if m.snap == nil || len(m.snap.Branches) == 0 {
		return nil
	}
	sel := m.reviewSelection()
	var drafts, ready []wizardStep
	for _, i := range sel {
		pr := m.prFor(i)
		if pr == nil || pr.State != "OPEN" || pr.Merged {
			continue
		}
		if pr.IsDraft {
			drafts = append(
				drafts,
				wizardStep{pr: pr, branch: m.snap.Branches[i].Name, kind: wizardReady},
			)
		} else {
			ready = append(
				ready,
				wizardStep{pr: pr, branch: m.snap.Branches[i].Name, kind: wizardDraft},
			)
		}
	}
	steps := drafts
	if len(steps) == 0 {
		steps = ready
	}
	if len(steps) == 0 {
		if len(sel) == 1 {
			return m.draftRefusal(sel[0])
		}
		return m.setFlash("no open PR in the selection", true)
	}
	return m.startWizard(steps)
}

// askReviewers asks people to review the PRs in the review selection that
// are still open, whether draft or ready for review. It leaves the draft
// state and existing reviewers as they are.
func (m *Model) askReviewers() tea.Cmd {
	if m.snap == nil || len(m.snap.Branches) == 0 {
		return nil
	}
	sel := m.reviewSelection()
	var steps []wizardStep
	for _, i := range sel {
		pr := m.prFor(i)
		if pr == nil || pr.State != "OPEN" || pr.Merged {
			continue
		}
		steps = append(steps, wizardStep{
			pr: pr, branch: m.snap.Branches[i].Name, kind: wizardReviewers,
		})
	}
	if len(steps) == 0 {
		if len(sel) == 1 {
			return m.draftRefusal(sel[0])
		}
		return m.setFlash("no open PR in the selection", true)
	}
	return m.startWizard(steps)
}

// draftRefusal explains why branch i's PR cannot change draft state.
func (m *Model) draftRefusal(i int) tea.Cmd {
	pr := m.prFor(i)
	if pr == nil {
		if m.prNumber(i) == 0 {
			return m.setFlash("no pull request for "+m.snap.Branches[i].Name, true)
		}
		return m.setFlash("PR state not loaded yet", true)
	}
	return m.setFlash(fmt.Sprintf("#%d is %s", pr.Number, strings.ToLower(pr.State)), true)
}

// draftToggle returns the title and command that mark the PRs nums ready for
// review, or with undo convert them to drafts.
func draftToggle(nums []string, undo bool) (string, string, []string) {
	verb, flag := "ready", ""
	if undo {
		verb, flag = "draft", " --undo"
	}
	if len(nums) == 1 {
		args := []string{"pr", "ready", nums[0]}
		if undo {
			args = append(args, "--undo")
		}
		return verb + " #" + nums[0], "gh", args
	}
	// gh pr ready takes one PR at a time.
	title := fmt.Sprintf("%s %d PRs", verb, len(nums))
	script := `for n; do gh pr ready "$n"` + flag + ` || exit; done`
	return title, "sh", append([]string{"-c", script, "sh"}, nums...)
}

func (m *Model) confirmUnstack() tea.Cmd {
	if !m.stackReady() {
		return m.notCurrentFlash()
	}
	m.mode = modeConfirm
	m.confirm = &confirmState{
		text: "unstack?",
		keys: []string{"y", "locally and on GitHub", "l", "local only", "n", "no"},
		actions: map[string]func(*Model) tea.Cmd{
			"y": func(m *Model) tea.Cmd { return m.stackOp("unstack", "unstack") },
			"l": func(m *Model) tea.Cmd { return m.stackOp("unstack --local", "unstack", "--local") },
		},
	}
	return nil
}

// --- prompt ---

func (m *Model) openPrompt(kind promptKind, value string) tea.Cmd {
	m.mode = modePrompt
	m.promptKind = kind
	m.input.SetValue(value)
	m.input.CursorEnd()
	switch kind {
	case promptAdd:
		m.input.Placeholder = "new branch name"
	case promptCommand:
		m.input.Placeholder = "subcommand and flags, e.g. rebase --upstack"
	}
	return m.input.Focus()
}

func (m Model) handlePromptKey(msg tea.KeyPressMsg) (tea.Model, tea.Cmd) {
	switch msg.String() {
	case "esc":
		m.mode = modeNormal
		m.input.Blur()
		return m, nil
	case "enter":
		m.mode = modeNormal
		m.input.Blur()
		value := strings.TrimSpace(m.input.Value())
		if value == "" {
			return m, nil
		}
		switch m.promptKind {
		case promptAdd:
			return m, m.stackOp("add "+value, "add", value)
		case promptCommand:
			args := strings.Fields(strings.TrimPrefix(value, "gh stack "))
			return m, m.runOp(
				"gh stack "+strings.Join(args, " "),
				"gh",
				append([]string{"stack"}, args...)...)
		}
		return m, nil
	}
	var cmd tea.Cmd
	m.input, cmd = m.input.Update(msg)
	return m, cmd
}
