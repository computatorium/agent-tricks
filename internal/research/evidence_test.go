package research

import (
	"context"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestPublicReaderEnforcesDestinationAtDial(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/redirect" {
			http.Redirect(w, r, "http://private.test/article", http.StatusFound)
			return
		}
		fmt.Fprint(w, "The fixture contains public evidence.")
	}))
	defer server.Close()

	for _, test := range []struct {
		name, url string
		wantDials []string
		blocked   bool
	}{
		{"public", "http://public.test/article", []string{"93.184.216.34:80"}, false},
		{"private name", "http://private.test/article", nil, true},
		{"private literal", "http://[::1]/article", nil, true},
		{"mixed DNS", "http://mixed.test/article", nil, true},
		{"redirect", "http://public.test/redirect", []string{"93.184.216.34:80"}, true},
	} {
		t.Run(test.name, func(t *testing.T) {
			var dialed []string
			resolve := func(ctx context.Context, _ string, host string) ([]netip.Addr, error) {
				switch host {
				case "public.test":
					return []netip.Addr{netip.MustParseAddr("93.184.216.34")}, nil
				case "private.test":
					return []netip.Addr{netip.MustParseAddr("192.168.1.2")}, nil
				case "mixed.test":
					return []netip.Addr{netip.MustParseAddr("93.184.216.34"), netip.MustParseAddr("fd00::1")}, nil
				default:
					return nil, fmt.Errorf("unexpected DNS name %s", host)
				}
			}
			client := publicClient(resolve, func(ctx context.Context, network, addr string) (net.Conn, error) {
				dialed = append(dialed, addr)
				return (&net.Dialer{}).DialContext(ctx, network, strings.TrimPrefix(server.URL, "http://"))
			})
			defer client.CloseIdleConnections()
			p, err := Read(t.Context(), client, Source{URL: test.url}, "")
			if test.blocked && (err == nil || !strings.Contains(err.Error(), "public IP addresses")) {
				t.Fatalf("wanted destination denial, got %v (%#v)", err, p)
			}
			if !test.blocked && (err != nil || p.Kind != "text") {
				t.Fatalf("public read failed: %#v %v", p, err)
			}
			if !slices.Equal(dialed, test.wantDials) {
				t.Fatalf("dialed %v, want %v", dialed, test.wantDials)
			}
		})
	}
}

func TestReaderDetectsAccessStateAndDeclaredCharset(t *testing.T) {
	const address = "https://example.org/source"
	for _, test := range []struct {
		name, media, body, match string
		wall                     bool
	}{
		{"public passkey article", "text/html", `<title>Sign in with passkeys</title><main><article><h1>Sign in with passkeys</h1><p>Passkeys use public-key authentication and eliminate password reuse.</p></article></main>`, "authentication", false},
		{"HTTP 200 subscription notice", "text/html", `<title>Sign in with passkeys</title><main><p>Subscribe to read the full article and get access to the complete archive.</p></main>`, "", true},
		{"HTML Windows-1252", "text/html; charset=windows-1252", "<p>The fixture compares a caf\xe9 with a second example in the study.</p>", "café", false},
		{"plain text Windows-1252", "text/plain; charset=windows-1252", "The fixture compares a caf\xe9 with a second example in the study.", "café", false},
	} {
		t.Run(test.name, func(t *testing.T) {
			client := &http.Client{Transport: transportFunc(func(r *http.Request) (*http.Response, error) {
				return response(r, 200, test.media, test.body), nil
			})}
			p, err := Read(t.Context(), client, Source{URL: address}, test.match)
			if test.wall {
				if err == nil || !strings.Contains(err.Error(), "access wall") {
					t.Fatalf("wanted access wall error, got %#v %v", p, err)
				}
				return
			}
			if err != nil || !strings.Contains(p.Text, test.match) {
				t.Fatalf("wanted %q in rendered passage, got %#v %v", test.match, p, err)
			}
		})
	}
}

func TestArxivPrefersPDFBeforeLabeledAbstract(t *testing.T) {
	const absURL = "https://arxiv.org/abs/1234.5678"
	const pdfURL = "https://arxiv.org/pdf/1234.5678"
	for _, test := range []struct {
		name, match, url, kind, location string
		pdf                              bool
	}{
		{"available PDF", "PDF-only phrase", pdfURL, "pdf", "PDF page 1", true},
		{"abstract fallback", "proposed result", absURL, "abstract", "arXiv abstract", false},
	} {
		t.Run(test.name, func(t *testing.T) {
			if test.pdf {
				fakePDFToText(t)
			}
			var visited []string
			client := &http.Client{Transport: transportFunc(func(r *http.Request) (*http.Response, error) {
				visited = append(visited, r.URL.Path)
				if r.URL.String() == pdfURL && test.pdf {
					return response(r, 200, "application/pdf", evidencePDF("This PDF-only phrase describes the measurement.")), nil
				}
				if r.URL.String() == absURL {
					return response(r, 200, "text/html", `<h1>Literature</h1><blockquote class="abstract mathjax">This is the proposed result, available in the abstract.</blockquote>`), nil
				}
				return response(r, 404, "text/plain", ""), nil
			})}
			b := Brief{Sources: []Source{{URL: absURL}}}
			p, err := Read(t.Context(), client, b.Sources[0], test.match)
			if err != nil || p.URL != test.url || p.Kind != test.kind || p.Location != test.location || !strings.Contains(p.Text, test.match) {
				t.Fatalf("wrong passage %#v %v", p, err)
			}
			want := []string{"/html/1234.5678", "/pdf/1234.5678"}
			if !test.pdf {
				want = append(want, "/abs/1234.5678")
			}
			if !slices.Equal(visited, want) {
				t.Fatalf("fetched %v, want %v", visited, want)
			}
			if err := b.AddPassage(1, p); err != nil || !strings.Contains(b.Render(false), test.location) {
				t.Fatalf("passage was not saved: %v\n%s", err, b.Render(false))
			}
		})
	}
}

func evidencePDF(text string) string {
	stream := "BT /F1 12 Tf 20 100 Td (" + text + ") Tj ET\n"
	objects := []string{
		"<< /Type /Catalog /Pages 2 0 R >>",
		"<< /Type /Pages /Kids [3 0 R] /Count 1 >>",
		"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 640 150] /Resources << /Font << /F1 4 0 R >> >> /Contents 5 0 R >>",
		"<< /Type /Font /Subtype /Type1 /BaseFont /Helvetica >>",
		fmt.Sprintf("<< /Length %d >>\nstream\n%sendstream", len(stream), stream),
	}
	var pdf strings.Builder
	pdf.WriteString("%PDF-1.4\n")
	offsets := make([]int, len(objects))
	for i, object := range objects {
		offsets[i] = pdf.Len()
		fmt.Fprintf(&pdf, "%d 0 obj\n%s\nendobj\n", i+1, object)
	}
	xref := pdf.Len()
	fmt.Fprintf(&pdf, "xref\n0 %d\n0000000000 65535 f \n", len(objects)+1)
	for _, offset := range offsets {
		fmt.Fprintf(&pdf, "%010d 00000 n \n", offset)
	}
	fmt.Fprintf(&pdf, "trailer\n<< /Size %d /Root 1 0 R >>\nstartxref\n%d\n%%%%EOF\n", len(objects)+1, xref)
	return pdf.String()
}

func TestFollowKeepsNewSameTitleLeadsAndSearchProvenance(t *testing.T) {
	const first = "https://arxiv.org/abs/1234.00001"
	const second = "https://arxiv.org/abs/1234.00002"
	const third = "https://arxiv.org/abs/1234.00003"
	long := strings.Repeat("identical title prefix ", 20)
	client := &http.Client{Transport: transportFunc(func(r *http.Request) (*http.Response, error) {
		var feed strings.Builder
		feed.WriteString("<feed>")
		for _, item := range []struct{ url, title string }{{first, long + "a"}, {second, long + "b"}, {third, long + "b"}} {
			fmt.Fprintf(&feed, "<entry><id>%s</id><title>%s</title><published>2026-10-20T00:00:00Z</published></entry>", item.url, item.title)
		}
		feed.WriteString("</feed>")
		return response(r, 200, "application/atom+xml", feed.String()), nil
	})}

	initial, _ := NewSearch("start", []string{"arxiv"}, "2026-01-01", "2026-11-17")
	_, candidates, err := Find(t.Context(), client, initial, 3)
	if err != nil || len(candidates) != 3 || candidates[0].Title != candidates[1].Title || candidates[1].Title != candidates[2].Title {
		t.Fatalf("distinct URLs with identical displayed titles were lost: %v %v", candidates, err)
	}
	b := Brief{}
	b.Append(initial, candidates[:1])
	follow, _ := NewSearch("replication", []string{"arxiv"}, initial.Since, initial.Until)
	follow, candidates, err = FindCandidates(t.Context(), client, follow, 1, len(b.Sources))
	if err != nil {
		t.Fatal(err)
	}
	b.AppendLimited(follow, candidates, 1)
	if len(b.Sources) != 2 || b.Sources[1].URL != second || !slices.Equal(b.Searches[1].SourceIDs, []int{1, 2}) {
		t.Fatalf("expected stable hit S1 and new S2, got %#v", b)
	}
	alternate := Brief{}
	alternate.Append(initial, candidates[:1])
	alternate.AppendLimited(follow, candidates[1:], 1)
	a, _ := json.Marshal(b.Searches[1])
	c, _ := json.Marshal(alternate.Searches[1])
	if string(a) == string(c) || !strings.Contains(string(a), `"source_ids":[1,2]`) || !strings.Contains(string(c), `"source_ids":[2]`) {
		t.Fatalf("indistinguishable JSON provenance: %s / %s", a, c)
	}
	for _, tc := range []struct {
		latex     bool
		both, new string
	}{
		{false, "replication · from 2026-01-01 · through 2026-11-17 [S1]", "replication · from 2026-01-01 · through 2026-11-17 [S2]"},
		{true, `replication \textperiodcentered{} from 2026-01-01 \textperiodcentered{} through 2026-11-17 \cite{s1} \cite{s2}`, `replication \textperiodcentered{} from 2026-01-01 \textperiodcentered{} through 2026-11-17 \cite{s2}`},
	} {
		if !strings.Contains(b.Render(tc.latex), tc.both) || !strings.Contains(alternate.Render(tc.latex), tc.new) {
			t.Fatalf("indistinguishable rendered provenance:\n%s\n%s", b.Render(tc.latex), alternate.Render(tc.latex))
		}
	}
}

func TestFindBreaksPeerTiesByFullDate(t *testing.T) {
	client := &http.Client{Transport: transportFunc(func(r *http.Request) (*http.Response, error) {
		if r.URL.Host == "export.arxiv.org" {
			return response(r, 200, "application/atom+xml", `<feed><entry><id>https://arxiv.org/abs/1234</id><title>Older</title><published>2026-01-30T00:00:00Z</published></entry></feed>`), nil
		}
		return response(r, 200, "application/json", `{"items":[{"full_name":"example/newer","html_url":"https://github.com/example/newer","pushed_at":"2026-11-06T00:00:00Z"}]}`), nil
	})}
	for _, providers := range [][]string{{"arxiv", "github"}, {"github", "arxiv"}} {
		s, _ := NewSearch("repository or paper", providers, "", "")
		_, found, err := Find(t.Context(), client, s, 1)
		if err != nil || len(found) != 1 || found[0].Date != "2026-11-06" {
			t.Fatalf("expected newest peer for %v, got %v %v", providers, found, err)
		}
	}
}

func TestRenderPreservesCitationsAndLabelsRetrievedEvidence(t *testing.T) {
	b := Brief{Question: "How is λ chosen? Compare café, ≤ and α.", Sources: []Source{{Title: "Choosing λ", URL: "https://example.org/paper?a=b%20c&d=e#results"}}}
	if err := b.AddNote("passage", "manually entered", nil); err == nil {
		t.Fatal("manual note accepted as a retrieved passage")
	}
	b.Notes = append(b.Notes, Note{Kind: "passage", Text: "legacy note without provenance"})
	if err := b.AddPassage(1, Passage{URL: "https://example.org/full", Location: "Page 3", Text: "The result supports λ.", Kind: "pdf"}); err != nil {
		t.Fatal(err)
	}
	if err := b.AddNote("finding", "    The limit was\n    measured.", []string{"1"}); err != nil {
		t.Fatal(err)
	}
	md := b.Render(false)
	for _, want := range []string{
		"The limit was measured. [S1](<https://example.org/paper", "## Read passages\n\nPage 3",
		"## Unverified earlier notes\n\nlegacy note", "[Opened copy](<https://example.org/full>)",
	} {
		if !strings.Contains(md, want) {
			t.Fatalf("missing %q in:\n%s", want, md)
		}
	}

	t.Run("Markdown link", func(t *testing.T) {
		pandoc := requireTool(t, "pandoc")
		cmd := exec.CommandContext(t.Context(), pandoc, "--from=commonmark", "--to=html")
		cmd.Stdin = strings.NewReader(md)
		output, err := cmd.CombinedOutput()
		if err != nil || !strings.Contains(string(output), `>S1</a>`) || strings.Contains(string(output), "<pre>") {
			t.Fatalf("expected clickable citation in rendered Markdown: %v\n%s", err, output)
		}
	})

	t.Run("pdfLaTeX citations", func(t *testing.T) {
		latex := requireTool(t, "pdflatex")
		dir := t.TempDir()
		if err := os.WriteFile(filepath.Join(dir, "brief.tex"), []byte(b.Render(true)), 0600); err != nil {
			t.Fatal(err)
		}
		for range 2 {
			cmd := exec.CommandContext(t.Context(), latex, "-interaction=nonstopmode", "-halt-on-error", "brief.tex")
			cmd.Dir = dir
			if output, err := cmd.CombinedOutput(); err != nil {
				t.Fatalf("pdfLaTeX compilation: %v\n%s\n%s", err, output, b.Render(true))
			}
		}
		log, err := os.ReadFile(filepath.Join(dir, "brief.log"))
		if err != nil || strings.Contains(string(log), "undefined citations") || strings.Contains(string(log), "undefined references") {
			t.Fatalf("citations unresolved: %v\n%s", err, log)
		}
	})
}

// requireTool returns the path of an external program, skipping the test unless
// the developer opted in with AX_TEST_TOOLS=1. Tests must not depend on what
// happens to be installed on the machine.
func requireTool(t *testing.T, name string) string {
	t.Helper()
	if os.Getenv("AX_TEST_TOOLS") != "1" {
		t.Skipf("set AX_TEST_TOOLS=1 to run tests that need %s", name)
	}
	path, err := exec.LookPath(name)
	if err != nil {
		t.Skipf("requires %s", name)
	}
	return path
}
