package ratings

import (
	"errors"
	"flag"
	"io"
	"strings"

	"agenttricks/internal/failure"
)

// newFlagSet is a flag set that stays silent, so parseFlags can word every
// mistake the way the other commands do.
func newFlagSet(command string) *flag.FlagSet {
	fs := flag.NewFlagSet(command, flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	return fs
}

// parseFlags parses args and turns the standard library's flag errors into
// the shapes of internal/failure, so a bad option reads and exits like it
// does in every other command. flag.ErrHelp is returned unchanged.
func parseFlags(fs *flag.FlagSet, command string, args []string) error {
	err := fs.Parse(args)
	if err == nil || errors.Is(err, flag.ErrHelp) {
		return err
	}
	text := err.Error()
	if name, ok := strings.CutPrefix(text, "flag provided but not defined: -"); ok {
		var known []string
		fs.VisitAll(func(f *flag.Flag) { known = append(known, f.Name) })
		return failure.UnknownOption("models "+command, name, known)
	}
	if name, ok := strings.CutPrefix(text, "flag needs an argument: -"); ok {
		return failure.MissingValue(name, "VALUE")
	}
	if rest, ok := strings.CutPrefix(text, "invalid value "); ok {
		if value, after, found := strings.Cut(rest, " for flag -"); found {
			name, cause, _ := strings.Cut(after, ": ")
			return failure.New("invalid value "+value+" for --"+name, cause).Misuse().WithHint("ax help models %s", command)
		}
	}
	if rest, ok := strings.CutPrefix(text, "invalid boolean"); ok {
		return failure.New("invalid option value", "invalid boolean"+rest).Misuse().WithHint("ax help models %s", command)
	}
	return failure.New("cannot read the options of ax models "+command, text).Misuse().WithHint("ax help models %s", command)
}
