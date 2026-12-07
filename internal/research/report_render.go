package research

import (
	"fmt"
	"net/url"
	"strings"
	"unicode"
)

var mdText = strings.NewReplacer("#", "\\#", "\\", "\\\\", "[", "\\[", "]", "\\]", "<", "&lt;", ">", "&gt;", "*", "\\*", "_", "\\_", "`", "\\`")
var texASCII = strings.NewReplacer("\\", `\textbackslash{}`, "{", `\{`, "}", `\}`, "$", `\$`, "&", `\&`, "%", `\%`, "#", `\#`, "_", `\_`, "^", `\textasciicircum{}`, "~", `\textasciitilde{}`)
var texUnicode = map[rune]string{
	'·': `\textperiodcentered{}`, '§': `\S{}`, '°': `\textdegree{}`,
	'“': "``", '”': "''", '‘': "`", '’': "'", '–': "--", '—': "---",
	'…': `\ldots{}`, '«': `\guillemotleft{}`, '»': `\guillemotright{}`,
}
var texMath = map[rune]string{
	'α': "alpha", 'β': "beta", 'γ': "gamma", 'δ': "delta", 'ε': "varepsilon",
	'ζ': "zeta", 'η': "eta", 'θ': "theta", 'ι': "iota", 'κ': "kappa",
	'λ': "lambda", 'μ': "mu", 'ν': "nu", 'ξ': "xi", 'ο': "o",
	'π': "pi", 'ρ': "rho", 'ς': "varsigma", 'σ': "sigma", 'τ': "tau",
	'υ': "upsilon", 'φ': "phi", 'χ': "chi", 'ψ': "psi", 'ω': "omega",
	'Γ': "Gamma", 'Δ': "Delta", 'Θ': "Theta", 'Λ': "Lambda", 'Ξ': "Xi",
	'Π': "Pi", 'Σ': "Sigma", 'Υ': "Upsilon", 'Φ': "Phi", 'Ψ': "Psi", 'Ω': "Omega",
	'∞': "infty", '≤': "le", '≥': "ge", '≠': "ne", '≈': "approx",
	'→': "to", '←': "leftarrow", '±': "pm", '×': "times", '÷': "div", '∓': "mp",
	'∂': "partial", '∇': "nabla", '∑': "sum", '∏': "prod", '∫': "int",
}

func latexText(input string) string {
	var out strings.Builder
	for _, r := range input {
		switch {
		case r <= 127:
			out.WriteString(texASCII.Replace(string(r)))
		case texUnicode[r] != "":
			out.WriteString(texUnicode[r])
		case r == '−':
			out.WriteString(`\ensuremath{-}`)
		case r == 'ο':
			out.WriteString(`\ensuremath{o}`)
		case texMath[r] != "":
			fmt.Fprintf(&out, `\ensuremath{\%s}`, texMath[r])
		case strings.ContainsRune("ΑΒΕΖΗΙΚΜΝΟΡΤΧ", r):
			out.WriteByte("ABEZHIKMNOPTX"[strings.Index("ΑΒΕΖΗΙΚΜΝΟΡΤΧ", string(r))/2])
		case unicode.IsSpace(r):
			out.WriteByte(' ')
		case unicode.Is(unicode.Latin, r) && r <= 0x17f:
			out.WriteRune(r)
		default:
			fmt.Fprintf(&out, `\texttt{U+%04X}`, r)
		}
	}
	return out.String()
}

func (b Brief) Render(latex bool) string {
	var out strings.Builder
	escape := func(text string) string { return mdText.Replace(strings.Join(strings.Fields(text), " ")) }
	heading := func(title string) { fmt.Fprintf(&out, "\n## %s\n\n", title) }
	if latex {
		escape = latexText
		heading = func(title string) { fmt.Fprintf(&out, "\n\\section*{%s}\n", title) }
		out.WriteString("\\documentclass{article}\n\\usepackage[T1]{fontenc}\n\\usepackage[unicode,hidelinks]{hyperref}\n\\begin{document}\n\\section*{Research brief}\n")
	} else {
		out.WriteString("# Research brief\n\n")
	}
	out.WriteString(escape(b.Question) + "\n")
	if b.Clarification != "" {
		heading("Clarification")
		out.WriteString(escape(b.Clarification) + "\n")
	}
	writeNote := func(n Note) {
		out.WriteString(escape(n.Text))
		if n.Passage != nil {
			writeURL(&out, n.Passage.URL, "Opened copy", latex)
		}
		for _, id := range n.Cites {
			b.writeCitation(&out, id, latex)
		}
		out.WriteString("\n\n")
	}
	if len(b.Synthesis) > 0 {
		heading("Lead synthesis")
		for _, n := range b.Synthesis {
			writeNote(n)
		}
	}
	for _, section := range sections {
		first := true
		for _, n := range b.Notes {
			if n.displayKind() != section.kind {
				continue
			}
			if first {
				heading(section.title)
				first = false
			}
			writeNote(n)
		}
	}
	b.renderSources(&out, escape, heading, latex)
	b.renderSearchRecord(&out, escape, heading, latex)
	if latex {
		fmt.Fprintf(&out, "\n\\small Research brief %s.\\end{document}\n", escape(b.ID))
	} else {
		fmt.Fprintf(&out, "\nBrief `%s`\n", b.ID)
	}
	return out.String()
}

func (b Brief) renderSources(out *strings.Builder, escape func(string) string, heading func(string), latex bool) {
	if len(b.Sources) == 0 {
		if len(b.Searches) > 0 {
			out.WriteString("No matching sources.\n")
		}
	} else {
		if latex {
			out.WriteString("\\begin{thebibliography}{99}\n")
		} else {
			heading("Sources")
		}
		for j, s := range b.Sources {
			if latex {
				fmt.Fprintf(out, "\\bibitem{s%d} %s. %s.", j+1, escape(s.Title), escape(s.label()))
				writeURL(out, s.URL, "", true)
				out.WriteByte('\n')
			} else {
				fmt.Fprintf(out, "%d. **%s** · %s.", j+1, escape(s.Title), escape(s.label()))
				writeURL(out, s.URL, "Open source", false)
				out.WriteByte('\n')
			}
			if s.Summary != "" {
				fmt.Fprintf(out, "   %s\n", escape(s.Summary))
			}
		}
		if latex {
			out.WriteString("\\end{thebibliography}\n")
		}
	}
}

func (b Brief) renderSearchRecord(out *strings.Builder, escape func(string) string, heading func(string), latex bool) {
	heading("Search record")
	for _, s := range b.Searches {
		row := s.Searched + " · " + strings.Join(s.Providers, ", ") + " · " + s.Query
		if s.Since != "" {
			row += " · from " + s.Since
		}
		if s.Until != "" {
			row += " · through " + s.Until
		}
		out.WriteString(escape(row))
		if s.SourceIDs != nil {
			if len(s.SourceIDs) == 0 {
				out.WriteString(escape(" · no matches"))
			} else {
				for _, id := range s.SourceIDs {
					b.writeCitation(out, id, latex)
				}
			}
		}
		out.WriteString("\n\n")
		if s.Mix != "" {
			out.WriteString(escape("Sources chosen · "+s.Mix) + "\n\n")
		}
		for _, hit := range s.Cache {
			out.WriteString(escape(hit) + "\n\n")
		}
		for _, issue := range s.Issues {
			out.WriteString(escape("Search gap · "+issue) + "\n\n")
		}
	}
}

func writeURL(out *strings.Builder, link, label string, latex bool) {
	if !WebURL(link) {
		return
	}
	if latex {
		u, _ := url.Parse(link)
		escaped := strings.NewReplacer("{", "%7B", "}", "%7D").Replace(u.String())
		fmt.Fprintf(out, " \\url{%s}", escaped)
	} else {
		fmt.Fprintf(out, " [%s](<%s>)", label, link)
	}
}

func (b Brief) writeCitation(out *strings.Builder, id int, latex bool) {
	if id < 1 || id > len(b.Sources) {
		return
	}
	if latex {
		fmt.Fprintf(out, " \\cite{s%d}", id)
		return
	}
	writeURL(out, b.Sources[id-1].URL, fmt.Sprintf("S%d", id), false)
}
