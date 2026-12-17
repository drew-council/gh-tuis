package ui

import (
	"bytes"
	"fmt"
	"hash/fnv"
	"html"
	"image/color"
	"net/url"
	"strconv"
	"strings"

	gansi "charm.land/glamour/v2/ansi"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"
	"github.com/yuin/goldmark"
	emojiast "github.com/yuin/goldmark-emoji/ast"
	"github.com/yuin/goldmark-emoji/definition"
	"github.com/yuin/goldmark/ast"
	"github.com/yuin/goldmark/extension"
	"github.com/yuin/goldmark/parser"
	"github.com/yuin/goldmark/renderer"
	"github.com/yuin/goldmark/text"
	"github.com/yuin/goldmark/util"
)

// Markdown renders text, such as a pull request's description, as lines at
// most width columns wide, with glamour, in the styles' palette. Text that
// glamour cannot render is wrapped as it is.
//
// Links show as short labels; see [linkLabels].
func (s Styles) Markdown(text string, width int) []string {
	width = max(8, width)
	// This is glamour.NewTermRenderer's pipeline, with links relabeled.
	md := goldmark.New(
		goldmark.WithExtensions(extension.GFM, extension.DefinitionList),
		goldmark.WithParserOptions(
			parser.WithAutoHeadingID(),
			parser.WithASTTransformers(util.Prioritized(linkLabels{s, width}, 1000)),
		),
	)
	// Set after the extensions, so their HTML renderers go.
	md.SetRenderer(renderer.NewRenderer(renderer.WithNodeRenderers(
		util.Prioritized(
			gansi.NewRenderer(gansi.Options{WordWrap: width, Styles: s.glamour()}),
			1000,
		),
	)))
	var buf bytes.Buffer
	out := ""
	if err := md.Convert([]byte(text), &buf); err == nil {
		out = buf.String()
	} else {
		out = s.Normal.Render(ansi.Wrap(text, width, ""))
	}
	lines := strings.Split(out, "\n")
	// glamour puts blank lines around the text, and pads lines to the width.
	blank := func(l string) bool { return strings.TrimSpace(ansi.Strip(l)) == "" }
	for len(lines) > 0 && blank(lines[0]) {
		lines = lines[1:]
	}
	for len(lines) > 0 && blank(lines[len(lines)-1]) {
		lines = lines[:len(lines)-1]
	}
	for i, l := range lines {
		text := strings.TrimRight(ansi.Strip(l), " ")
		lines[i] = ansi.Truncate(l, lipgloss.Width(text), "")
	}
	return lines
}

// glamour is the palette as a glamour style: headings bold, code set apart,
// links in the accent color, and everything else quiet.
func (s Styles) glamour() gansi.StyleConfig {
	hex := func(c color.Color) *string {
		r, g, b, _ := c.RGBA()
		v := fmt.Sprintf("#%02x%02x%02x", r>>8, g>>8, b>>8)
		return &v
	}
	yes := true
	margin := func(n uint) *uint { return &n }
	quote := GlyphConn + " "
	surface := s.flavor.Surface0().Hex
	// Latte's peach is too faint on its surface, so code is set apart by its
	// background alone there, as on GitHub.
	code := s.Peach
	if !s.Dark {
		code = s.Text
	}
	return gansi.StyleConfig{
		Document: gansi.StyleBlock{
			StylePrimitive: gansi.StylePrimitive{Color: hex(s.Text)},
			Margin:         margin(0),
		},
		BlockQuote: gansi.StyleBlock{
			StylePrimitive: gansi.StylePrimitive{Color: hex(s.Muted)},
			Indent:         margin(1),
			IndentToken:    &quote,
		},
		List: gansi.StyleList{LevelIndent: 2},
		Heading: gansi.StyleBlock{
			StylePrimitive: gansi.StylePrimitive{BlockSuffix: "\n", Bold: &yes},
		},
		Strikethrough: gansi.StylePrimitive{CrossedOut: &yes},
		Emph:          gansi.StylePrimitive{Italic: &yes},
		Strong:        gansi.StylePrimitive{Bold: &yes},
		HorizontalRule: gansi.StylePrimitive{
			Color: hex(s.Border), Format: "\n────────\n",
		},
		Item:        gansi.StylePrimitive{BlockPrefix: "• "},
		Enumeration: gansi.StylePrimitive{BlockPrefix: ". "},
		Task: gansi.StyleTask{
			Ticked: "[✓] ", Unticked: "[ ] ",
		},
		Link:      gansi.StylePrimitive{Color: hex(s.Faint)},
		LinkText:  gansi.StylePrimitive{Color: hex(s.Accent)},
		Image:     gansi.StylePrimitive{Color: hex(s.Faint)},
		ImageText: gansi.StylePrimitive{Color: hex(s.Muted), Format: "image: {{.text}}"},
		Code: gansi.StyleBlock{
			StylePrimitive: gansi.StylePrimitive{
				Color: hex(code), BackgroundColor: &surface,
			},
		},
		CodeBlock: gansi.StyleCodeBlock{
			StyleBlock: gansi.StyleBlock{
				StylePrimitive: gansi.StylePrimitive{Color: hex(s.Muted)},
				Margin:         margin(2),
			},
			Theme: "catppuccin-" + s.flavor.Name(),
		},
		Table: gansi.StyleTable{
			StyleBlock: gansi.StyleBlock{StylePrimitive: gansi.StylePrimitive{Color: hex(s.Text)}},
		},
		DefinitionTerm:        gansi.StylePrimitive{Bold: &yes},
		DefinitionDescription: gansi.StylePrimitive{BlockPrefix: "\n  "},
	}
}

// linkLabels shows each link as a short label that fits on a line, with
// the whole URL in an OSC 8 hyperlink.
//
// glamour would print the URL itself, wrapped over several lines. A
// terminal that does not get the hyperlink, such as one behind herdr,
// finds the URL in the text instead, and on a wrapped one opens only the
// first line's part. A label has no scheme, so nothing finds a part of it.
//
// glamour renders only the node kinds it knows, so the label goes in an
// emoji node, whose text it writes as it is.
type linkLabels struct {
	st    Styles
	width int
}

func (t linkLabels) Transform(doc *ast.Document, reader text.Reader, _ parser.Context) {
	src := reader.Source()
	var links []ast.Node
	_ = ast.Walk(doc, func(n ast.Node, entering bool) (ast.WalkStatus, error) {
		if !entering {
			return ast.WalkContinue, nil
		}
		switch n.Kind() {
		case ast.KindLink, ast.KindAutoLink:
			links = append(links, n)
			return ast.WalkSkipChildren, nil
		}
		return ast.WalkContinue, nil
	})
	for _, n := range links {
		n.Parent().ReplaceChild(n.Parent(), n, t.label(n, src))
	}
}

func (t linkLabels) label(n ast.Node, src []byte) ast.Node {
	var dest, label string
	switch n := n.(type) {
	case *ast.Link:
		dest, label = string(n.Destination), plainText(n, src)
	case *ast.AutoLink:
		dest, label = string(n.URL(src)), string(n.Label(src))
		if n.AutoLinkType == ast.AutoLinkEmail && !strings.HasPrefix(dest, "mailto:") {
			dest = "mailto:" + dest
		}
	}
	label = strings.TrimSpace(html.UnescapeString(label))
	if label == "" || strings.Contains(label, "://") {
		label = linkLabel(dest, max(12, min(t.width-8, 60)))
	}
	// One SGR for the whole label: lipgloss underlines rune by rune.
	style := ansi.Style{}.ForegroundColor(t.st.Accent)
	tok := style.Styled(label)
	if u, err := url.Parse(dest); err == nil && u.Scheme != "" {
		h := fnv.New32a()
		_, _ = h.Write([]byte(dest))
		id := "id=" + strconv.FormatUint(uint64(h.Sum32()), 10)
		tok = ansi.SetHyperlink(
			dest,
			id,
		) + style.Underline(true).
			Styled(label) +
			ansi.ResetHyperlink()
	}
	return emojiast.NewEmoji(nil, &definition.Emoji{Unicode: []rune(tok)})
}

// plainText is the text of n's descendants, without their markup.
func plainText(n ast.Node, src []byte) string {
	var b strings.Builder
	_ = ast.Walk(n, func(c ast.Node, entering bool) (ast.WalkStatus, error) {
		if !entering {
			return ast.WalkContinue, nil
		}
		switch c := c.(type) {
		case *ast.Text:
			b.Write(c.Segment.Value(src))
			if c.SoftLineBreak() {
				b.WriteByte(' ')
			}
		case *ast.String:
			b.Write(c.Value)
		}
		return ast.WalkContinue, nil
	})
	return b.String()
}

// linkLabel is raw as text at most w columns wide: without its scheme,
// query, or trailing slash, and with the middle of a long path left out.
// A GitHub pull request or issue is owner/repo#number.
func linkLabel(raw string, w int) string {
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" {
		return ansi.Truncate(strings.TrimPrefix(raw, "mailto:"), w, "…")
	}
	host := strings.TrimPrefix(u.Host, "www.")
	parts := strings.FieldsFunc(u.Path, func(r rune) bool { return r == '/' })
	if host == "github.com" && len(parts) >= 4 && (parts[2] == "pull" || parts[2] == "issues") {
		if _, err := strconv.Atoi(parts[3]); err == nil {
			return ansi.Truncate(parts[0]+"/"+parts[1]+"#"+parts[3], w, "…")
		}
	}
	tail := ""
	if u.RawQuery != "" {
		tail += "?…"
	}
	if u.Fragment != "" {
		tail += "#" + u.Fragment
	}
	label := host + strings.TrimSuffix(u.Path, "/") + tail
	if len(parts) > 1 && lipgloss.Width(label) > w {
		label = host + "/…/" + parts[len(parts)-1] + tail
	}
	return ansi.Truncate(label, w, "…")
}
