package ui

import (
	"regexp"
	"slices"
	"strings"
	"testing"

	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"
)

// plain is the rendered lines without color or trailing spaces.
func plain(lines []string) []string {
	out := make([]string, len(lines))
	for i, l := range lines {
		out[i] = strings.TrimRight(ansi.Strip(l), " ")
	}
	return out
}

func TestMarkdown(t *testing.T) {
	body := "<!-- Describe the change. -->\n## Why\nSessions *expired* early, see #12.\n\n\n\n" +
		"### What\n- **First** item that is long enough to wrap around\n" +
		"- [x] Second\n\n> quoted\n\n```go\nfunc main() {}\n```\n"
	got := plain(NewStyles(true).Markdown(body, 30))
	want := []string{
		"Why",
		"",
		"Sessions expired early, see",
		"#12.",
		"",
		"What",
		"",
		"• First item that is long",
		"enough to wrap around",
		"[✓] Second",
		"",
		"│ quoted",
		"",
		"  func main() {}",
	}
	if !slices.Equal(got, want) {
		t.Fatalf("got:\n%s\nwant:\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
}

func TestMarkdownFitsWidthAndStyles(t *testing.T) {
	st := NewStyles(true)
	lines := st.Markdown("## Head\n\n"+strings.Repeat("word ", 40)+"`code`", 24)
	for _, l := range lines {
		if w := lipgloss.Width(l); w > 24 {
			t.Fatalf("line is %d columns wide, over 24: %q", w, ansi.Strip(l))
		}
	}
	// glamour sets a color along with other attributes in one sequence.
	peach := strings.TrimSuffix(strings.TrimPrefix(FgSeq(st.Peach), "\x1b["), "m")
	if !strings.Contains(strings.Join(lines, "\n"), peach) {
		t.Fatal("inline code should be in the palette's peach")
	}
	if got := st.Markdown("", 24); len(got) != 0 {
		t.Fatalf("no text should render no lines, got %q", got)
	}
}

// A link shows as a label that fits on a line and has no scheme, and its
// hyperlink holds the whole URL.
func TestMarkdownLinks(t *testing.T) {
	long := "https://github.com/acme/auth-service/blob/main/internal/gateway/handlers/login.go#L120-L180"
	pr := "https://github.com/acme/auth-service/pull/412"
	body := "See " + long + " and <" + pr + ">, or [the guide](" + long + ")."
	lines := NewStyles(true).Markdown(body, 40)
	want := []string{
		"See github.com/…/login.go#L120-L180 and",
		"acme/auth-service#412, or the guide.",
	}
	if got := plain(lines); !slices.Equal(got, want) {
		t.Fatalf("got:\n%s\nwant:\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
	// glamour ends the sequence with BEL.
	joined := strings.Join(lines, "\n")
	for u, want := range map[string]int{long: 2, pr: 1} {
		if n := strings.Count(joined, ";"+u+"\a"); n != want {
			t.Errorf("%d hyperlinks to %s, want %d", n, u, want)
		}
	}
	// Each hyperlink's text starts with an SGR that underlines it.
	opens := regexp.MustCompile("\x1b\\]8;id=[^;]*;[^\a]+\a\x1b\\[([0-9;]*)m").
		FindAllStringSubmatch(joined, -1)
	if len(opens) != 3 {
		t.Fatalf("%d hyperlinks, want 3", len(opens))
	}
	for _, m := range opens {
		if p := m[1]; !strings.HasPrefix(p, "4;") && !strings.HasSuffix(p, ";4") {
			t.Errorf("hyperlink SGR %q does not underline", p)
		}
	}
}

func TestLinkLabel(t *testing.T) {
	for _, tc := range []struct{ raw, want string }{
		{"https://example.com/guides/logging/", "example.com/guides/logging"},
		{"https://www.example.com/a?x=1#top", "example.com/a?…#top"},
		{"https://github.com/acme/web/issues/7", "acme/web#7"},
		{"https://example.com/a/very/long/path/to/some/file.go", "example.com/…/file.go"},
		{"mailto:dev@example.com", "dev@example.com"},
	} {
		if got := linkLabel(tc.raw, 30); got != tc.want {
			t.Errorf("%s: %q, want %q", tc.raw, got, tc.want)
		}
	}
}
