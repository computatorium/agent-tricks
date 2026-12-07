<h1 align="center">
  <img src="internal/dash/web/ax.svg" width="48" height="48" alt=""><br>
  Agent Tricks
</h1>

`ax` plans coding-agent teams, searches public sources, and tracks model usage and cost across harnesses in your terminal or browser.

Try it using Go 1.26.2 or later.

```sh
go run ./cmd/ax --help
go run ./cmd/ax plan .x2 review -- "Review the patch"
go run ./cmd/ax dash web --offline  # open the printed local URL
```

Press Ctrl-C to stop the server. For the terminal dashboard, run `go run ./cmd/ax dash --offline`. The usage guide is available with `go run ./cmd/ax help usage`.

To install the CLI and its integrations for detected harnesses, run

```sh
go run ./tools/setup install
```

To remove the binary, integrations and local ax state, run `go run ./tools/setup uninstall`. Add `--keep-config` to keep your settings.
