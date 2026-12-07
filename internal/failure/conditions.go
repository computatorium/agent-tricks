package failure

import (
	"errors"
	"io/fs"
	"strings"
)

// The conditions every command shares. Each has one wording, so the same
// condition reads the same wherever it happens.

// UnknownCommand is a first word that is no command, alias, shape or guide.
func UnknownCommand(name string, known []string) *Error {
	e := New(`unknown command "`+name+`"`, "no command, alias, shape or guide has that name").Misuse()
	if near := Nearest(name, known); near != "" {
		return e.WithHint("ax %s is the nearest name; ax help lists them all", near)
	}
	return e.WithHint("ax help")
}

// UnknownSubcommand is a word that is not one of a command's subcommands.
func UnknownSubcommand(command, name string, known []string) *Error {
	e := New(`unknown subcommand "`+name+`" of ax `+command, "it has "+strings.Join(known, ", ")).Misuse()
	if near := Nearest(name, known); near != "" {
		return e.WithHint("ax %s %s", command, near)
	}
	return e.WithHint("ax help %s", command)
}

// UnknownOption is a flag a command does not take.
func UnknownOption(command, name string, known []string) *Error {
	e := New("unknown option --"+name+" for ax "+command, "the command does not take it").Misuse()
	if near := Nearest(name, known); near != "" {
		return e.WithHint("--%s is the nearest option; ax help %s lists them all", near, command)
	}
	return e.WithHint("ax help %s", command)
}

// UnknownValue is a value outside a finite set, which is listed. kind names
// what the value is, such as "output mode".
func UnknownValue(kind, value string, valid []string) *Error {
	e := New("unknown "+kind+` "`+value+`"`, "the values are "+strings.Join(valid, ", ")).Misuse()
	if near := Nearest(value, valid); near != "" {
		e.Hint = near
	}
	return e
}

// MissingValue is a flag given without the value it takes.
func MissingValue(option, placeholder string) *Error {
	return New("missing value for --"+option, "it takes "+placeholder).Misuse().WithHint("--%s %s", option, placeholder)
}

// UnwantedValue is a value given to a switch.
func UnwantedValue(option string) *Error {
	return New("unexpected value for --"+option, "it is a switch and takes none").Misuse().WithHint("--%s", option)
}

// WrongArguments is a command given words that do not fit its syntax, or too
// few of them. syntax is the words after "ax", such as "resume RUN".
func WrongArguments(command, syntax string) *Error {
	return New("cannot run ax "+command, "the arguments do not fit its syntax").Misuse().WithHint("ax %s", strings.TrimSpace(syntax))
}

// platformNames are what users call the systems Go names in GOOS.
var platformNames = map[string]string{"darwin": "macOS", "linux": "Linux", "windows": "Windows"}

// Unsupported is a feature that does not work on this operating system. It
// names the ones that work and wraps errors.ErrUnsupported.
func Unsupported(doing, goos string, works ...string) *Error {
	names := make([]string, len(works))
	for i, name := range works {
		names[i] = platformName(name)
	}
	why := "it is not supported on " + platformName(goos)
	if len(names) > 0 {
		why = "it works on " + list(names) + ", not on " + platformName(goos)
	}
	return New("cannot "+doing, why).Wrapping(errors.ErrUnsupported)
}

func platformName(goos string) string {
	if name, ok := platformNames[goos]; ok {
		return name
	}
	return goos
}

// list joins names as "a, b and c".
func list(names []string) string {
	if len(names) < 2 {
		return strings.Join(names, "")
	}
	return strings.Join(names[:len(names)-1], ", ") + " and " + names[len(names)-1]
}

// MissingTool is an external program ax needs and cannot find. get says how
// to get it.
func MissingTool(doing, tool, get string) *Error {
	return New("cannot "+doing, tool+" is not installed or not on PATH").WithHint("%s", get)
}

// File is a file that is missing or cannot be read or written.
func File(doing, path string, err error) *Error {
	why := Explain(err)
	var pathErr *fs.PathError
	switch {
	case errors.Is(err, fs.ErrNotExist):
		why = path + " does not exist"
	case errors.Is(err, fs.ErrPermission):
		why = "no permission for " + path
	case !errors.As(err, &pathErr) && !strings.Contains(why, path):
		why = path + ": " + why
	}
	return New("cannot "+doing, why).Wrapping(err)
}

// NotGitRepository is a directory where work that needs git cannot be done.
func NotGitRepository(doing, dir string) *Error {
	return New("cannot "+doing, dir+" is not a git repository").
		WithHint("git init && git add -A && git commit -m start, or add --read-only")
}

// NotInstalled is a harness whose program is not on this computer.
func NotInstalled(harness, program string) *Error {
	return New("cannot use "+harness, program+" is not installed or not on PATH").WithHint("ax doctor")
}

// SwitchedOff is a command whose feature switch is off. invocation is the
// words after "ax".
func SwitchedOff(invocation, feature string) *Error {
	return New("cannot run ax "+invocation, feature+" is disabled").WithHint("ax enable %s", feature)
}

// Network is a request that could not reach its host. offline names the flag
// or setting that avoids the request, or is "" when there is none.
func Network(doing, host string, err error, offline string) *Error {
	e := New("cannot "+doing, "the network is unavailable (no answer from "+host+")").Wrapping(err)
	if offline != "" {
		return e.WithHint("check the connection, or add %s", offline)
	}
	return e.WithHint("check the connection and run the command again")
}

// Nearest returns the candidate closest to word, or "" when none is near.
// A candidate that word begins counts as one edit away.
func Nearest(word string, candidates []string) string {
	word = strings.ToLower(strings.TrimSpace(word))
	best, bestDistance := "", 1<<30
	for _, candidate := range candidates {
		distance := editDistance(word, candidate)
		if strings.HasPrefix(candidate, word) && len(word) >= 2 {
			distance = min(distance, 1)
		}
		if distance < bestDistance {
			best, bestDistance = candidate, distance
		}
	}
	if bestDistance <= max(1, min(2, len(word)/2), min(len(word), len(best))/3) {
		return best
	}
	return ""
}

func editDistance(a, b string) int {
	x, y := []rune(a), []rune(b)
	row := make([]int, len(y)+1)
	for j := range row {
		row[j] = j
	}
	for i := 1; i <= len(x); i++ {
		diagonal := row[0]
		row[0] = i
		for j := 1; j <= len(y); j++ {
			cost := 1
			if x[i-1] == y[j-1] {
				cost = 0
			}
			diagonal, row[j] = row[j], min(row[j]+1, row[j-1]+1, diagonal+cost)
		}
	}
	return row[len(y)]
}
