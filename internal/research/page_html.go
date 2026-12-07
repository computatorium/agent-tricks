package research

import (
	"bytes"
	"strings"

	"golang.org/x/net/html"
)

func pageParse(body []byte) *html.Node {
	doc, err := html.Parse(bytes.NewReader(body))
	if err != nil {
		return &html.Node{} // the parser accepts any input; an empty tree yields no results
	}
	return doc
}

func pageAttr(n *html.Node, key string) string {
	for _, a := range n.Attr {
		if a.Key == key {
			return a.Val
		}
	}
	return ""
}

func pageHasClass(n *html.Node, class string) bool {
	for _, c := range strings.Fields(pageAttr(n, "class")) {
		if c == class {
			return true
		}
	}
	return false
}

// pageFind returns every element under n, in document order, that the test accepts.
func pageFind(n *html.Node, test func(*html.Node) bool) []*html.Node {
	var out []*html.Node
	var walk func(*html.Node)
	walk = func(n *html.Node) {
		if n.Type == html.ElementNode && test(n) {
			out = append(out, n)
		}
		for c := n.FirstChild; c != nil; c = c.NextSibling {
			walk(c)
		}
	}
	walk(n)
	return out
}

func pageFirst(n *html.Node, test func(*html.Node) bool) *html.Node {
	if found := pageFind(n, test); len(found) > 0 {
		return found[0]
	}
	return nil
}

func pageText(n *html.Node) string {
	if n == nil {
		return ""
	}
	var b strings.Builder
	var walk func(*html.Node)
	walk = func(n *html.Node) {
		if n.Type == html.TextNode {
			b.WriteString(n.Data)
		}
		for c := n.FirstChild; c != nil; c = c.NextSibling {
			walk(c)
		}
	}
	walk(n)
	return strings.Join(strings.Fields(b.String()), " ")
}

func pageTag(tag, class string) func(*html.Node) bool {
	return func(n *html.Node) bool { return n.Data == tag && pageHasClass(n, class) }
}
