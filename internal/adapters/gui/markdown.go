package gui

import (
	"regexp"
	"strings"
)

// The markdown PR descriptions and comments use most: paragraphs, headings,
// lists, fenced code, and inline code and bold. Anything else shows as typed.

type mdKind int

const (
	mdPara mdKind = iota
	mdHeading
	mdList
	mdCode
)

type mdBlock struct {
	kind  mdKind
	text  string   // a paragraph, a heading or code
	level int      // a heading's
	items []mdItem // a list's
}

type mdItem struct{ mark, text string }

var (
	htmlComment = regexp.MustCompile(`(?s)<!--.*?-->`)
	headingRE   = regexp.MustCompile(`^(#{1,6})\s+(.*)$`)
	itemRE      = regexp.MustCompile(`^([-*+]|\d+[.)])\s+(.*)$`)
)

func parseMarkdown(src string) []mdBlock {
	var (
		out   []mdBlock
		para  []string
		items []mdItem
	)
	flush := func() {
		if len(para) > 0 {
			out = append(out, mdBlock{kind: mdPara, text: strings.Join(para, " ")})
			para = nil
		}
		if len(items) > 0 {
			out = append(out, mdBlock{kind: mdList, items: items})
			items = nil
		}
	}
	src = htmlComment.ReplaceAllString(strings.ReplaceAll(src, "\r\n", "\n"), "")
	lines := strings.Split(src, "\n")
	for i := 0; i < len(lines); i++ {
		t := strings.TrimSpace(lines[i])
		if strings.HasPrefix(t, "```") || strings.HasPrefix(t, "~~~") {
			flush()
			fence := t[:3]
			var code []string
			for i++; i < len(lines) && !strings.HasPrefix(strings.TrimSpace(lines[i]), fence); i++ {
				code = append(code, lines[i])
			}
			out = append(out, mdBlock{kind: mdCode, text: strings.Join(code, "\n")})
			continue
		}
		if t == "" {
			flush()
			continue
		}
		if m := headingRE.FindStringSubmatch(t); m != nil {
			flush()
			out = append(out, mdBlock{kind: mdHeading, level: len(m[1]), text: m[2]})
			continue
		}
		if m := itemRE.FindStringSubmatch(t); m != nil {
			if len(para) > 0 {
				flush()
			}
			items = append(items, listItem(m[1], m[2]))
			continue
		}
		if len(items) > 0 && lines[i] != t {
			// an indented line goes on with the item above it
			items[len(items)-1].text += " " + t
			continue
		}
		if len(items) > 0 {
			flush()
		}
		para = append(para, t)
	}
	flush()
	return out
}

func listItem(mark, text string) mdItem {
	switch {
	case strings.HasPrefix(text, "[ ] "):
		return mdItem{"☐", text[4:]}
	case strings.HasPrefix(text, "[x] "), strings.HasPrefix(text, "[X] "):
		return mdItem{"☑", text[4:]}
	case strings.ContainsAny(mark[:1], "-*+"):
		return mdItem{"•", text}
	}
	return mdItem{mark, text}
}

// inlineRE finds inline code and bold, the inline markup rendered.
var inlineRE = regexp.MustCompile("`[^`]+`|\\*\\*[^*]+\\*\\*")
