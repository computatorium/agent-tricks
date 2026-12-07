package project

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
)

const begin = "<!-- ax:begin -->"
const end = "<!-- ax:end -->"
const agentsPath = "AGENTS.md"

func Instructions(dir, name string, rules []string, write bool) (string, error) {
	return InstructionsContext(context.Background(), dir, name, rules, write)
}

func InstructionsContext(ctx context.Context, dir, name string, rules []string, write bool) (string, error) {
	for _, rule := range rules {
		if strings.TrimSpace(rule) == "" || !safeLine(rule) {
			return "", errors.New("each rule must fit on one line without a marker")
		}
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		return "", err
	}
	defer root.Close()
	packages, err := Discover(dir, name)
	if err != nil {
		return "", err
	}
	block := instructionBlock(root, packages, rules)
	if write {
		lock, err := lockProject(ctx, root, "agents")
		if err != nil {
			return "", err
		}
		defer lock.Close()
	}
	previous, err := readProjectFile(root, agentsPath)
	if err != nil {
		return "", err
	}
	before := string(previous.data)
	after, err := mergeInstructionBlock(before, block)
	if err != nil {
		return "", err
	}
	if after == before {
		return "AGENTS.md is current\n", nil
	}
	if write {
		if err := ctx.Err(); err != nil {
			return "", err
		}
		if err := replaceProjectFile(root, agentsPath, previous, []byte(after)); err != nil {
			return "", err
		}
	}
	return instructionDiff(before, after), nil
}

func instructionBlock(root *os.Root, packages []Package, rules []string) string {
	var b strings.Builder
	fmt.Fprintln(&b, begin)
	b.WriteString("## Project checks\n\n")
	for _, p := range packages {
		for _, l := range p.Languages {
			if l.Name == "Generic" {
				b.WriteString("- Follow the checked-in toolchain and local package rules.\n")
				continue
			}
			fmt.Fprintf(&b, "- Follow the checked-in %s toolchain", l.Name)
			if p.Path != "." {
				fmt.Fprintf(&b, " for %s", inlineCode(p.Path))
			}
			b.WriteString(".\n")
			var commands []string
			for _, check := range [][2]string{{"build", l.Build}, {"format", l.Format}, {"test", l.Test}, {"lint", l.Lint}, {"benchmark", l.Bench}} {
				if check[1] != "" {
					commands = append(commands, check[0]+" "+inlineCode(check[1]))
				}
			}
			if len(commands) > 0 {
				fmt.Fprintf(&b, "  Confirm these suggested commands against local rules. %s.\n", strings.Join(commands, ", "))
			}
		}
	}
	for _, rule := range rules {
		fmt.Fprintln(&b, "- "+rule)
	}
	entries, _ := fs.ReadDir(root.FS(), ".github/workflows")
	for _, entry := range entries {
		name := entry.Name()
		ext := filepath.Ext(name)
		if entry.Type().IsRegular() && (ext == ".yml" || ext == ".yaml") {
			fmt.Fprintf(&b, "- Follow the checks in %s.\n", inlineCode(".github/workflows/"+name))
		}
	}
	b.WriteString(end)
	return b.String()
}

func inlineCode(s string) string {
	if !safeLine(s) {
		s = fmt.Sprintf("%q", s)
	}
	fence := "`"
	for strings.Contains(s, fence) {
		fence += "`"
	}
	if len(fence) > 1 {
		s = " " + s + " "
	}
	return fence + s + fence
}

func mergeInstructionBlock(before, block string) (string, error) {
	from, to, fenced, err := instructionSpan(before)
	if err != nil {
		return "", err
	}
	newline := "\n"
	if i := strings.IndexByte(before, '\n'); i > 0 && before[i-1] == '\r' {
		newline = "\r\n"
		block = strings.ReplaceAll(block, "\n", newline)
	}
	if from >= 0 {
		return before[:from] + block + before[to:], nil
	}
	if fenced {
		return "", errors.New("close the AGENTS.md code fence or <pre> block before adding an ax block")
	}
	separator := ""
	if before != "" && !strings.HasSuffix(before, "\n") {
		separator = newline
	}
	if before != "" && !strings.HasSuffix(before, newline+newline) {
		separator += newline
	}
	return before + separator + block + newline, nil
}

func instructionSpan(s string) (from, to int, fenced bool, err error) {
	from, to = -1, -1
	var offset, fenceLength int
	var fence byte
	var pre bool
	for raw := range strings.SplitAfterSeq(s, "\n") {
		line := strings.TrimSuffix(strings.TrimSuffix(raw, "\n"), "\r")
		if fenceLength == 0 {
			html := strings.ToLower(strings.TrimSpace(line))
			if rest, ok := strings.CutPrefix(html, "<pre"); ok && (rest == "" || strings.ContainsRune("> \t", rune(rest[0]))) {
				pre = true
			}
			if pre {
				for _, rest := range strings.Split(html, "</pre")[1:] {
					if strings.HasPrefix(strings.TrimLeft(rest, " \t"), ">") {
						pre = false
						break
					}
				}
				offset += len(raw)
				continue
			}
			marker := strings.TrimRight(line, " \t")
			switch marker {
			case begin:
				if from >= 0 {
					return -1, -1, false, errors.New("AGENTS.md contains duplicate ax begin markers")
				}
				from = offset
			case end:
				if from < 0 || to >= 0 {
					return -1, -1, false, errors.New("AGENTS.md contains unmatched ax end markers")
				}
				to = offset + len(line)
			}
		}
		trimmed := strings.TrimLeft(line, " ")
		if len(line)-len(trimmed) <= 3 && len(trimmed) >= 3 && (trimmed[0] == '`' || trimmed[0] == '~') {
			i := 1
			for i < len(trimmed) && trimmed[i] == trimmed[0] {
				i++
			}
			switch {
			case fenceLength == 0 && i >= 3:
				fence, fenceLength = trimmed[0], i
			case fenceLength > 0 && trimmed[0] == fence && i >= fenceLength && strings.TrimSpace(trimmed[i:]) == "":
				fenceLength = 0
			}
		}
		offset += len(raw)
	}
	if from >= 0 && to < 0 {
		return -1, -1, false, errors.New("AGENTS.md contains an ax begin marker without its end marker")
	}
	return from, to, fenceLength > 0 || pre, nil
}

func instructionDiff(before, after string) string {
	oldLines := strings.SplitAfter(before, "\n")
	newLines := strings.SplitAfter(after, "\n")
	if oldLines[len(oldLines)-1] == "" {
		oldLines = oldLines[:len(oldLines)-1]
	}
	if newLines[len(newLines)-1] == "" {
		newLines = newLines[:len(newLines)-1]
	}
	prefix := 0
	for prefix < min(len(oldLines), len(newLines)) && oldLines[prefix] == newLines[prefix] {
		prefix++
	}
	oldLines, newLines = oldLines[prefix:], newLines[prefix:]
	for len(oldLines) > 0 && len(newLines) > 0 && oldLines[len(oldLines)-1] == newLines[len(newLines)-1] {
		oldLines, newLines = oldLines[:len(oldLines)-1], newLines[:len(newLines)-1]
	}
	var b strings.Builder
	b.WriteString("--- AGENTS.md\n+++ AGENTS.md\n")
	oldStart, newStart := prefix, prefix
	if len(oldLines) > 0 {
		oldStart++
	}
	if len(newLines) > 0 {
		newStart++
	}
	fmt.Fprintf(&b, "@@ -%d,%d +%d,%d @@\n", oldStart, len(oldLines), newStart, len(newLines))
	for _, side := range []struct {
		prefix byte
		lines  []string
	}{{'-', oldLines}, {'+', newLines}} {
		for _, line := range side.lines {
			b.WriteByte(side.prefix)
			b.WriteString(line)
			if !strings.HasSuffix(line, "\n") {
				b.WriteString("\n\\ No newline at end of file\n")
			}
		}
	}
	return b.String()
}
