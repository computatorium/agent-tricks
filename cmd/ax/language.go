package main

import (
	"agenttricks/internal/failure"
	"context"
	"encoding/json"
	"io"
	"os"
	"strings"

	"agenttricks/internal/project"
)

func (a app) language(ctx context.Context) error {
	w := a.o.words
	switch w[0] {
	case "list":
		r, e := project.LanguageRegistry(a.dir)
		if e != nil {
			return e
		}
		if a.o.has("json") {
			return a.writeJSON(r)
		}
		for _, l := range r {
			a.printer().Print(l.Name)
		}
		return nil
	case "show":
		if len(w) != 2 {
			return a.showUsage("lang")
		}
		l, e := project.LanguageByName(a.dir, w[1])
		if e != nil {
			return e
		}
		return a.writeJSON(l)
	case "detect":
		p, e := project.Discover(a.dir, a.o.get("lang", ""))
		if e != nil {
			return e
		}
		if !a.o.has("json") {
			for _, pkg := range p {
				if len(pkg.Unreadable) > 0 {
					a.logPrinter().Note("note: could not read " + strings.Join(pkg.Unreadable, ", ") + " in " + pkg.Path)
				}
			}
		}
		return a.writeJSON(p)
	case "register":
		if len(w) != 2 {
			return a.showUsage("lang")
		}
		f, e := os.Open(w[1])
		if e != nil {
			return e
		}
		defer f.Close()
		var l project.LanguageSpec
		d := json.NewDecoder(f)
		d.DisallowUnknownFields()
		if e = d.Decode(&l); e != nil {
			return e
		}
		if d.Decode(new(json.RawMessage)) != io.EOF {
			return failure.New("cannot register the language", "the file must hold exactly one JSON object").WithHint("ax lang show go prints one to copy")
		}
		return project.RegisterLanguageContext(ctx, a.dir, l)
	}
	return a.showUsage("lang")
}
