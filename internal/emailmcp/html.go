package emailmcp

import (
	"regexp"
	"strings"

	"golang.org/x/net/html"
)

var excessiveNewlines = regexp.MustCompile(`\n{3,}`)

// htmlToText turns an HTML mail body into readable plain text. Script, style
// and head content is skipped, and block-level tags produce line breaks.
func htmlToText(value string) string {
	doc, err := html.Parse(strings.NewReader(value))
	if err != nil {
		return value
	}

	var b strings.Builder
	type walkItem struct {
		node    *html.Node
		skip    bool
		closing bool
	}
	isBlockBoundary := func(tag string) bool {
		switch tag {
		case "p", "div", "li", "tr":
			return true
		default:
			return false
		}
	}

	stack := []walkItem{{node: doc}}
	for len(stack) > 0 {
		item := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		n := item.node
		if n == nil {
			continue
		}
		if item.closing {
			if isBlockBoundary(n.Data) && !item.skip {
				b.WriteByte('\n')
			}
			continue
		}

		skip := item.skip
		switch n.Type {
		case html.ElementNode:
			switch n.Data {
			case "script", "style", "head":
				skip = true
			case "br":
				if !skip {
					b.WriteByte('\n')
				}
			default:
				if isBlockBoundary(n.Data) && !skip {
					b.WriteByte('\n')
				}
			}
		case html.TextNode:
			if !skip {
				b.WriteString(n.Data)
			}
		}

		if n.Type == html.ElementNode && isBlockBoundary(n.Data) {
			stack = append(stack, walkItem{node: n, skip: skip, closing: true})
		}
		for child := n.LastChild; child != nil; child = child.PrevSibling {
			stack = append(stack, walkItem{node: child, skip: skip})
		}
	}

	return strings.TrimSpace(excessiveNewlines.ReplaceAllString(b.String(), "\n\n"))
}
