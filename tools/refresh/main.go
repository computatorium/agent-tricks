// Command refresh updates the evidence datasets from a source checkout. The
// work lives in internal/ratings/refresh so the installed ax can do the same.
package main

import (
	"errors"
	"flag"
	"fmt"
	"os"

	"agenttricks/internal/ratings/refresh"
)

func main() {
	err := refresh.Run(os.Args[1:])
	if err != nil && !errors.Is(err, flag.ErrHelp) {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
