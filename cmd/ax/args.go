package main

import (
	"agenttricks/internal/failure"
	"fmt"
	"slices"
	"strconv"
	"strings"
)

// options are a command's arguments after parsing against its flag table.
type options struct {
	words, task []string
	raw         []string // the arguments untouched, for commands that forward them
	values      map[string][]string
}

func contains(names, key string) bool {
	for name := range strings.FieldsSeq(names) {
		if name == key {
			return true
		}
	}
	return false
}

// splitSharedPrefix separates leading shared flags (--project, --host,
// --profile) from the command that follows them.
func splitSharedPrefix(args []string) (prefix, rest []string, err error) {
	i := 0
	for i < len(args) {
		arg := args[i]
		if arg == "--" {
			return nil, nil, failure.New("cannot find a command", `"--" came before any command name`).Misuse().WithHint("ax help")
		}
		name, flag := strings.CutPrefix(arg, "--")
		key, _, inline := strings.Cut(name, "=")
		if !flag || !isShared(key) {
			break
		}
		i++
		if !inline {
			if i >= len(args) || strings.HasPrefix(args[i], "--") {
				return nil, nil, failure.MissingValue(key, sharedPlaceholder(key))
			}
			i++
		}
	}
	return args[:i], args[i:], nil
}

// parseArgs reads args against the command's flag table. Words before "--"
// that are not flags land in words, and everything after it in task.
func (c *command) parseArgs(args []string) (options, error) {
	o := options{values: make(map[string][]string)}
	for i := 0; i < len(args); i++ {
		arg := args[i]
		if arg == "--" {
			o.task = args[i+1:]
			break
		}
		text, isFlag := strings.CutPrefix(arg, "--")
		if !isFlag || c.verbatim != nil && c.verbatim(o.words) {
			o.words = append(o.words, arg)
			continue
		}
		name, value, inline := strings.Cut(text, "=")
		spec, known := c.flag(name)
		switch {
		case !known:
			return o, c.unknownFlag(name)
		case spec.value == "" && inline:
			return o, failure.UnwantedValue(name)
		case spec.value == "":
			value = "true"
		case !inline && c.bareAllowed(name) && (i+1 >= len(args) || strings.HasPrefix(args[i+1], "--")):
			value = ""
		case !inline:
			i++
			if i >= len(args) || strings.HasPrefix(args[i], "--") {
				return o, failure.MissingValue(name, spec.value)
			}
			value = args[i]
		}
		o.values[name] = append(o.values[name], value)
	}
	return o, nil
}

func (c *command) unknownFlag(name string) error {
	var names []string
	for _, spec := range slices.Concat(c.flags, sharedFlags) {
		names = append(names, spec.name)
	}
	return failure.UnknownOption(c.name, name, names)
}

// sharedPlaceholder is the value a shared flag takes, as help shows it.
func sharedPlaceholder(name string) string {
	for _, spec := range sharedFlags {
		if spec.name == name {
			return spec.value
		}
	}
	return "VALUE"
}

// asksForHelp reports whether --help or -h appears among the arguments before
// any "--" separator, skipping flag values and a verbatim tail.
func (c *command) asksForHelp(args []string) bool {
	var words []string
	for i := 0; i < len(args); i++ {
		arg := args[i]
		if arg == "--" || c.verbatim != nil && c.verbatim(words) {
			return false
		}
		if arg == "--help" || arg == "-h" {
			return true
		}
		if name, ok := strings.CutPrefix(arg, "--"); ok {
			if spec, known := c.flag(name); known && spec.value != "" && i+1 < len(args) && !strings.HasPrefix(args[i+1], "--") {
				i++
			}
			continue
		}
		words = append(words, arg)
	}
	return false
}

func (o options) get(key, fallback string) string {
	v := o.values[key]
	if len(v) > 0 {
		return v[len(v)-1]
	}
	return fallback
}
func (o options) has(key string) bool { return len(o.values[key]) != 0 }
func (o options) integer(key string, fallback int) (int, error) {
	if !o.has(key) {
		return fallback, nil
	}
	n, err := strconv.Atoi(o.get(key, ""))
	if err != nil || n < 0 {
		return 0, failure.New(fmt.Sprintf("cannot use --%s %s", key, o.get(key, "")), "it needs a whole number, 0 or more").Misuse().WithHint("--%s 3", key)
	}
	return n, nil
}
func (o options) text() string { return strings.Join(o.task, " ") }
func need(words []string, n int, usage string) error {
	if len(words) != n {
		command, _, _ := strings.Cut(usage, " ")
		return failure.WrongArguments(command, usage)
	}
	return nil
}
