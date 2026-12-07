package ratings

import (
	"io"
	"strings"
	"testing"
	"time"

	"agenttricks/internal/failure"
)

func TestBadOptionsReadAndExitLikeOtherCommands(t *testing.T) {
	tests := []struct {
		name string
		args []string
		want string
		hint string
	}{
		{"unknown option", []string{"scores", "--provder", "x"}, "ax: unknown option --provder for ax models scores", "hint: --provider is the nearest option"},
		{"unknown option on ladder", []string{"ladder", "--bogus"}, "ax: unknown option --bogus for ax models ladder", "hint: ax help models ladder"},
		{"missing value", []string{"prices", "--model"}, "ax: missing value for --model", "hint: --model VALUE"},
		{"invalid number", []string{"scores", "--max-cost", "abc"}, "ax: invalid value", "hint: ax help models scores"},
		{"negative limit", []string{"scores", "--max-cost", "-3"}, "ax: invalid value for --max-cost", "hint: --max-cost 1"},
		{"unknown sort", []string{"ladder", "--sort", "price"}, `ax: unknown ladder sort "price"`, ""},
		{"unknown subcommand", []string{"score"}, `ax: unknown subcommand "score" of ax models`, "hint: ax models scores"},
		{"unexpected argument", []string{"prices", "gpt"}, `ax: unexpected prices argument "gpt"`, "hint: --model ID"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			err := Run(tc.args, io.Discard, io.Discard, time.Duration(0))
			if err == nil {
				t.Fatal("no error")
			}
			if got := failure.Status(err); got != failure.StatusMisused {
				t.Errorf("exit status = %d, want %d", got, failure.StatusMisused)
			}
			lines := strings.Join(failure.Lines(err), "\n")
			if !strings.Contains(lines, tc.want) || !strings.Contains(lines, tc.hint) {
				t.Errorf("lines = %q, want %q and %q", lines, tc.want, tc.hint)
			}
		})
	}
}
