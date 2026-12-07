package main

import (
	"encoding/json"
	"strings"
	"testing"
)

// Every row and subcommand that offers --json writes JSON with it (G-010).
func TestEveryListingOffersJSONOnlyIfItWritesJSON(t *testing.T) {
	for _, c := range allCommands() {
		if !c.hasFlag("json") {
			continue
		}
		words := [][]string{nil}
		if len(c.subs) > 0 {
			words = nil
			for _, s := range c.subs {
				words = append(words, []string{s})
			}
		}
		for _, w := range words {
			name := c.name + " " + strings.Join(w, " ")
			if c.noJSON != nil && c.noJSON(c.effectiveWords(w)) {
				continue
			}
			switch c.name {
			case "run", "resume", "apply", "hook", "notify", "awake", "dash", "reset", "usage", "install", "uninstall", "eval", "bench", "update":
				continue
			}
			call := testCLI(t)
			args := append(append([]string{c.name}, w...), "--json")
			out, err := call(args...)
			if err != nil {
				// Needs arguments; the error is not this test's subject, but a
				// failed --json must leave standard output empty (R14).
				if out != "" {
					t.Errorf("ax %s --json failed (%v) and still wrote %q", name, err, out)
				}
				continue
			}
			if !json.Valid([]byte(out)) {
				t.Errorf("ax %s --json wrote %q", name, out)
			}
		}
	}
}
