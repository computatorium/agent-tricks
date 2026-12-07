package research

import (
	"agenttricks/internal/failure"
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"agenttricks/internal/process"

	"golang.org/x/net/html"
	"golang.org/x/net/html/charset"
)

var errAccessWall = errors.New("source presented an access wall")

type Passage struct {
	URL      string `json:"url"`
	Location string `json:"location"`
	Text     string `json:"text"`
	Kind     string `json:"kind"`
}

// Read retrieves an original only on request. The returned locator identifies the text actually read.
func Read(ctx context.Context, client *http.Client, s Source, match string) (Passage, error) {
	if !WebURL(s.URL) {
		return Passage{}, errors.New("source needs a public HTTP URL")
	}
	if client == nil {
		client = sharedClient()
	}
	u, _ := url.Parse(s.URL)
	path := strings.Trim(u.EscapedPath(), "/")
	if strings.EqualFold(u.Hostname(), "github.com") && strings.Count(path, "/") == 1 {
		data, err := get(ctx, client, "https://api.github.com/repos/"+path+"/readme", nil, "application/vnd.github+json")
		if err != nil {
			return Passage{}, err
		}
		var doc struct {
			Content, Path, SHA string
			URL                string `json:"html_url"`
		}
		if err = json.Unmarshal(data, &doc); err != nil {
			return Passage{}, err
		}
		if !WebURL(doc.URL) {
			return Passage{}, errors.New("GitHub returned no public README link")
		}
		body, err := base64.StdEncoding.DecodeString(doc.Content)
		if err != nil {
			return Passage{}, err
		}
		p, err := selectPassage(doc.URL, doc.Path+" · blob "+doc.SHA, string(body), match)
		p.Kind = "repository"
		return p, err
	}
	if strings.EqualFold(u.Hostname(), "arxiv.org") && strings.HasPrefix(path, "abs/") {
		paper := strings.TrimPrefix(path, "abs/")
		var failures []error
		for i, link := range []string{"https://arxiv.org/html/" + paper, "https://arxiv.org/pdf/" + paper, s.URL} {
			p, err := readPage(ctx, client, link, match, i == 2)
			if err == nil {
				return p, nil
			}
			if ctx.Err() != nil {
				return Passage{}, ctx.Err()
			}
			var pause sourcePause
			if errors.Is(err, errAccessWall) || errors.As(err, &pause) {
				return Passage{}, err
			}
			failures = append(failures, err)
		}
		return Passage{}, fmt.Errorf("no readable arXiv version: %w", errors.Join(failures...))
	}
	return readPage(ctx, client, s.URL, match, false)
}

func readPage(ctx context.Context, client *http.Client, link, match string, abstract bool) (Passage, error) {
	resp, err := openPage(ctx, client, link)
	if err != nil {
		return Passage{}, err
	}
	defer resp.Body.Close()
	switch resp.StatusCode {
	case http.StatusUnauthorized, http.StatusForbidden, http.StatusProxyAuthRequired, http.StatusTooManyRequests, http.StatusUnavailableForLegalReasons:
		return Passage{}, fmt.Errorf("%w (HTTP %d)", errAccessWall, resp.StatusCode)
	}
	if resp.StatusCode != http.StatusOK {
		return Passage{}, fmt.Errorf("source returned HTTP %d; use another public copy", resp.StatusCode)
	}
	link = resp.Request.URL.String()
	if !WebURL(link) || loginPage(resp.Request.URL.Path) {
		return Passage{}, errAccessWall
	}
	if !abstract && strings.EqualFold(resp.Request.URL.Hostname(), "arxiv.org") && strings.HasPrefix(resp.Request.URL.Path, "/abs/") {
		return Passage{}, errors.New("full text redirected to the abstract")
	}
	const maxBody = 8 << 20
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxBody+1))
	if err != nil {
		return Passage{}, err
	}
	if len(body) > maxBody {
		return Passage{}, errors.New("source exceeds the 8 MiB reader limit; open the original in your host")
	}
	return passageFromBody(ctx, resp.Request.URL, resp.Header.Get("Content-Type"), body, match, abstract)
}

// passageFromBody turns a fetched document into a passage according to its media type.
func passageFromBody(ctx context.Context, u *url.URL, contentType string, body []byte, match string, abstract bool) (Passage, error) {
	link := u.String()
	var err error
	media, params, _ := mime.ParseMediaType(contentType)
	if bytes.HasPrefix(body, []byte("%PDF-")) || media == "application/pdf" {
		p, err := readPDF(ctx, link, body, match)
		p.Kind = "pdf"
		return creditedPassage(u, p, err)
	}
	switch media {
	case "text/plain", "text/markdown":
		if abstract {
			return Passage{}, errors.New("arXiv abstract has no readable HTML")
		}
		text := bytes.NewReader(body)
		var decoded io.Reader = text
		if label := params["charset"]; label != "" {
			decoded, err = charset.NewReaderLabel(label, text)
			if err != nil {
				return Passage{}, err
			}
		}
		data, err := io.ReadAll(decoded)
		if err != nil {
			return Passage{}, err
		}
		p, err := selectPassage(link, "public text", string(data), match)
		p.Kind = "text"
		return creditedPassage(u, p, err)
	case "text/html", "application/xhtml+xml":
		decoded, err := charset.NewReader(bytes.NewReader(body), contentType)
		if err != nil {
			return Passage{}, err
		}
		root, err := html.Parse(decoded)
		if err != nil {
			return Passage{}, err
		}
		if abstract {
			return arxivAbstract(root, link, match)
		}
		p, err := htmlPassage(root, link, match)
		p.Kind = "html"
		return creditedPassage(u, p, err)
	default:
		return Passage{}, fmt.Errorf("unsupported source type %q; open the original in your host", media)
	}
}

// Attribute the final document even when discovery or a redirect used another host.
func creditedPassage(u *url.URL, p Passage, err error) (Passage, error) {
	if err != nil {
		return p, err
	}
	host := strings.ToLower(u.Hostname())
	switch {
	case wikipediaHost(host) && p.Kind == "html":
		p.Location = "Wikipedia contributors · excerpt · CC BY-SA 4.0 (https://creativecommons.org/licenses/by-sa/4.0/) · " + p.Location
	case host == "www.gov.uk" || host == "assets.publishing.service.gov.uk":
		p.Location = "GOV.UK · Public sector information under the Open Government Licence v3.0 where indicated (https://www.nationalarchives.gov.uk/doc/open-government-licence/version/3/) · see original for third-party notices · " + p.Location
	case host == "hollis.harvard.edu":
		p.Location = "Harvard Library catalog · bibliographic metadata from Harvard Library, OCLC and the Library of Congress · " + p.Location
	}
	return p, nil
}

func openPage(ctx context.Context, client *http.Client, link string) (*http.Response, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, link, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", "ax-research/0.1")
	req.Header.Set("Accept", "text/html,application/pdf,text/plain;q=0.8,*/*;q=0.1")
	return client.Do(req)
}

func loginPage(path string) bool {
	for segment := range strings.SplitSeq(strings.ToLower(path), "/") {
		switch segment {
		case "login", "signin", "sign-in", "captcha", "challenge-platform":
			return true
		}
	}
	return false
}

func nodeText(n *html.Node) string {
	var text strings.Builder
	for child := range n.Descendants() {
		if child.Type == html.TextNode {
			text.WriteString(child.Data)
			text.WriteByte(' ')
		}
	}
	return strings.Join(strings.Fields(text.String()), " ")
}

func arxivAbstract(doc *html.Node, link, match string) (Passage, error) {
	for n := range doc.Descendants() {
		if hasClass(n, "abstract") {
			p, err := selectPassage(link, "arXiv abstract", nodeText(n), match)
			if err == nil {
				p.Kind = "abstract"
				return p, nil
			}
		}
	}
	return Passage{}, errors.New("no matching arXiv abstract")
}

func hasClass(n *html.Node, class string) bool {
	for _, attr := range n.Attr {
		if attr.Key == "class" {
			for candidate := range strings.FieldsSeq(attr.Val) {
				if candidate == class {
					return true
				}
			}
		}
	}
	return false
}

func accessNotice(text string) bool {
	text = strings.ToLower(text)
	for _, notice := range []string{
		"just a moment", "access denied", "verify you are human", "checking your browser",
		"please verify that you are human", "please sign in to continue", "sign in to continue",
		"please log in to", "please sign in to", "log in to read", "sign in to read",
		"subscribe to read", "please subscribe", "subscription required", "a subscription is required",
		"this content is only available to subscribers", "this article is only available to subscribers",
		"you must be logged in", "you must sign in", "you need to sign in", "enable javascript and cookies to continue",
	} {
		if strings.HasPrefix(text, notice) {
			return true
		}
	}
	return false
}

func htmlPassage(doc *html.Node, link, match string) (Passage, error) {
	root := doc
	var selected Passage
	for n := range doc.Descendants() {
		if n.Type != html.ElementNode {
			continue
		}
		if n.Data == "main" || n.Data == "article" {
			if root == doc || root.Data == "main" && n.Data == "article" {
				root = n
			}
		}
		for _, attr := range n.Attr {
			if attr.Key == "id" {
				switch attr.Val {
				case "challenge-form", "cf-challenge-running", "cf-please-wait":
					return Passage{}, errAccessWall
				}
			}
		}
	}
	section := "page"
	for n := range root.Descendants() {
		if n.Type != html.ElementNode {
			continue
		}
		switch n.Data {
		case "h1", "h2", "h3", "h4":
			section = excerpt(nodeText(n), 160)
		case "p", "pre", "blockquote":
			skip := false
			for p := range n.Ancestors() {
				if p.Data == "nav" || p.Data == "footer" || p.Data == "aside" || p.Data == "form" {
					skip = true
					break
				}
			}
			if skip {
				continue
			}
			body := nodeText(n)
			if n.Data == "p" && accessNotice(body) {
				return Passage{}, errAccessWall
			}
			if selected.Text != "" || len(body) < 32 {
				continue
			}
			if p, err := selectPassage(link, section, body, match); err == nil {
				selected = p
			}
		}
	}
	if selected.Text != "" {
		return selected, nil
	}
	return Passage{}, errors.New("no matching readable passage; try another phrase or public copy")
}

func selectPassage(link, location, body, match string) (Passage, error) {
	text := strings.Join(strings.Fields(body), " ")
	match = strings.TrimSpace(match)
	if text == "" {
		return Passage{}, errors.New("empty source text")
	}
	// Match rune windows so Unicode case folding cannot split UTF-8 or shift offsets.
	runes := []rune(text)
	if match != "" {
		folded := strings.Map(unicode.ToLower, text)
		at := strings.Index(folded, strings.Map(unicode.ToLower, match))
		if at < 0 {
			return Passage{}, errors.New("no passage matches the requested phrase")
		}
		runes = runes[max(0, utf8.RuneCountInString(folded[:at])-100):]
	}
	return Passage{URL: link, Location: location, Text: excerpt(string(runes[:min(len(runes), 901)]), 900)}, nil
}

func readPDF(ctx context.Context, link string, data []byte, match string) (Passage, error) {
	text, err := pdfText(ctx, data)
	if err != nil {
		return Passage{}, err
	}
	for i, page := range strings.Split(text, "\f") {
		if p, err := selectPassage(link, fmt.Sprintf("PDF page %d", i+1), page, match); err == nil {
			return p, nil
		}
	}
	return Passage{}, errors.New("no matching text in PDF")
}

// pdfText extracts text with pdftotext. The PDF goes to a temporary file, not
// standard input: Xpdf's pdftotext cannot read "-" as its input, Poppler's can.
func pdfText(ctx context.Context, data []byte) (string, error) {
	binary, err := exec.LookPath("pdftotext")
	if err != nil {
		return "", failure.MissingTool("read this PDF", "pdftotext", "install poppler (it provides pdftotext), or open the PDF in your harness")
	}
	dir, err := os.MkdirTemp("", "ax-pdf-")
	if err != nil {
		return "", err
	}
	defer os.RemoveAll(dir)
	input := filepath.Join(dir, "source.pdf")
	if err := os.WriteFile(input, data, 0o600); err != nil {
		return "", err
	}
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	cmd := process.Command(ctx, binary, "-enc", "UTF-8", input, "-")
	cmd.Dir = dir
	out, err := process.Output(ctx, cmd)
	const maxText = 4 << 20
	if len(out) > maxText {
		return "", errors.New("extracted PDF exceeds 4 MiB")
	}
	if err != nil {
		return "", fmt.Errorf("read PDF: %w", err)
	}
	return string(out), nil
}
