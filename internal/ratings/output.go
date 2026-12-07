package ratings

import (
	"io"
	"os"

	"agenttricks/internal/ui"
)

// newPrinter writes to out with the capabilities its destination has, so the
// tables are plain when out is a pipe or a file.
func newPrinter(out io.Writer) *ui.Printer {
	return ui.New(out, ui.Detect(out, os.Getenv, ui.ModeAuto))
}
