package measure

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"runtime/debug"
	"slices"
	"strings"
	"time"

	"agenttricks/internal/catalog"
	"agenttricks/internal/core"
	"agenttricks/internal/dirs"
	"agenttricks/internal/failure"
	"agenttricks/internal/process"
	"agenttricks/internal/ui"
)

const (
	fixtureModels = 1000
	fixtureFamily = "benchmark-fixture"
	fixtureTask   = "Review source spans for parser errors"
)

type sample struct {
	Elapsed time.Duration `json:"elapsed_ns"`
	RSS     int64         `json:"peak_rss_bytes,omitempty"`
	// rssUnsupported is set when this platform cannot report peak memory.
	rssUnsupported bool
}

type benchmarkRow struct {
	Workload string        `json:"workload"`
	First    sample        `json:"first"`
	P50      time.Duration `json:"p50_ns"`
	P95      time.Duration `json:"p95_ns"`
	PeakRSS  int64         `json:"peak_rss_bytes,omitempty"`
	Warm     []sample      `json:"warm"`
}

type benchmark struct {
	Binary    string         `json:"binary"`
	Go        string         `json:"go"`
	Platform  string         `json:"platform"`
	CPUs      int            `json:"logical_cpus"`
	Build     []string       `json:"build_flags,omitempty"`
	Revision  string         `json:"revision,omitempty"`
	Inventory int            `json:"inventory_models"`
	Shape     string         `json:"shape"`
	CountMode string         `json:"counts"`
	Workloads []benchmarkRow `json:"workloads"`
	// Notes say what this platform could not measure.
	Notes []string `json:"notes,omitempty"`
}

type workload struct {
	name  string
	args  []string
	check func([]byte) error
}

// maxSamples bounds --samples so a typo cannot ask for an absurd allocation.
const maxSamples = 100000

func Command(args []string, out io.Writer) error {
	return CommandContext(context.Background(), args, out)
}

func CommandContext(ctx context.Context, args []string, out io.Writer) error {
	flags := flag.NewFlagSet("ax bench", flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	n := flags.Int("samples", 30, "warm launches per workload")
	timeout := flags.Duration("timeout", 10*time.Second, "time limit per launch")
	asJSON := flags.Bool("json", false, "emit raw samples as JSON")
	if err := flags.Parse(args); err != nil {
		return err
	}
	if flags.NArg() != 0 {
		return failure.WrongArguments("bench", "bench [--samples N] [--timeout DURATION] [--json]")
	}
	if *n < 1 || *timeout <= 0 {
		return failure.New("invalid --samples or --timeout", "both must be positive").Misuse().WithHint("--samples 30 --timeout 10s")
	}
	if *n > maxSamples {
		return failure.Newf(fmt.Sprintf("invalid --samples %d", *n), "at most %d are allowed", maxSamples).Misuse().WithHint("--samples %d", maxSamples)
	}
	binary, err := os.Executable()
	if err != nil {
		return err
	}
	dir, err := os.MkdirTemp("", "ax-bench-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(dir)
	result, err := runBenchmark(ctx, binary, dir, *n, *timeout)
	if err != nil {
		return err
	}
	if *asJSON {
		enc := json.NewEncoder(out)
		enc.SetIndent("", "  ")
		return enc.Encode(result)
	}
	return result.print(out)
}

func runBenchmark(ctx context.Context, binary, project string, n int, timeout time.Duration) (benchmark, error) {
	config := filepath.Join(project, ".ax")
	if err := os.MkdirAll(config, 0700); err != nil {
		return benchmark{}, err
	}
	if err := os.WriteFile(filepath.Join(config, "config.toml"), nil, 0600); err != nil {
		return benchmark{}, err
	}
	cache := filepath.Join(project, "cache")
	source, err := seedFixture(ctx, cache)
	if err != nil {
		return benchmark{}, err
	}
	const shape = "2x_x5"
	const counts = "total"
	result := benchmark{
		Binary: binary, Go: runtime.Version(), Platform: runtime.GOOS + "/" + runtime.GOARCH,
		CPUs:      runtime.NumCPU(),
		Inventory: fixtureModels, Shape: shape, CountMode: counts,
	}
	result.addBuildInfo()
	for _, load := range benchmarkWorkloads(project, shape, counts, source) {
		row, err := measureWorkload(ctx, binary, project, cache, timeout, n, load)
		if err != nil {
			return benchmark{}, err
		}
		if row.rssUnsupported {
			result.Notes = append(result.Notes, "Peak RSS is not measured on "+result.Platform+".")
			row.rssUnsupported = false
		}
		result.Workloads = append(result.Workloads, row.benchmarkRow)
	}
	result.Notes = slices.Compact(result.Notes)
	return result, nil
}

func (b *benchmark) addBuildInfo() {
	info, ok := debug.ReadBuildInfo()
	if !ok {
		return
	}
	for _, setting := range info.Settings {
		if setting.Key == "vcs.revision" {
			b.Revision = setting.Value
		}
		if strings.HasPrefix(setting.Key, "-") {
			b.Build = append(b.Build, setting.Key+"="+setting.Value)
		}
	}
}

func benchmarkWorkloads(project, shape, counts string, source catalog.InventorySource) []workload {
	return []workload{
		{name: "Help", args: []string{"--help"}, check: func(data []byte) error {
			if !bytes.HasPrefix(data, []byte("ax ")) {
				return errors.New("missing help output")
			}
			return nil
		}},
		{name: "Offline expand", args: []string{
			"expand", "_", "build", "--project", project, "--host", "codex", "--", fixtureTask,
		}, check: func(data []byte) error {
			if !bytes.Contains(data, []byte(fixtureTask)) || !bytes.Contains(data, []byte("Host  codex")) {
				return errors.New("missing expanded task or host")
			}
			return nil
		}},
		{name: "Cached plan", args: []string{
			"plan", shape, "orchestration",
			"--counts", counts, "--project", project, "--host", "codex", "--format", "json",
			"--provider", source.Provider, "--route", source.Route, "--api", source.Format,
			"--endpoint", source.Endpoint, "--account", source.Account,
			"--model", "builder=" + fixtureFamily + "@latest",
			"--", fixtureTask,
		}, check: checkPlan},
	}
}

// measuredRow is a row plus whether this platform could not report memory.
type measuredRow struct {
	benchmarkRow
	rssUnsupported bool
}

func measureWorkload(ctx context.Context, binary, project, cache string, timeout time.Duration, n int, load workload) (measuredRow, error) {
	row := measuredRow{benchmarkRow: benchmarkRow{Workload: load.name, Warm: make([]sample, 0, n)}}
	for i := 0; i <= n; i++ {
		current, err := runSample(ctx, binary, project, cache, timeout, load)
		if err != nil {
			return measuredRow{}, fmt.Errorf("%s launch %d: %w", load.name, i+1, err)
		}
		row.rssUnsupported = row.rssUnsupported || current.rssUnsupported
		row.PeakRSS = max(row.PeakRSS, current.RSS)
		if i == 0 {
			row.First = current
		} else {
			row.Warm = append(row.Warm, current)
		}
	}
	row.P50, row.P95 = percentiles(row.Warm)
	return row, nil
}

func runSample(ctx context.Context, binary, project, cache string, timeout time.Duration, load workload) (sample, error) {
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	cmd := process.Command(ctx, binary, load.args...)
	cmd.Dir = project
	cmd.Env = append(cmd.Environ(),
		dirs.ConfigVariable+"="+filepath.Join(project, "config"),
		dirs.StateVariable+"="+filepath.Join(project, "state"),
		dirs.CacheVariable+"="+cache,
	)
	start := time.Now()
	data, err := process.Output(ctx, cmd)
	elapsed := time.Since(start)
	if ctx.Err() != nil {
		return sample{}, ctx.Err()
	}
	if err != nil {
		var exit *exec.ExitError
		if errors.As(err, &exit) && len(exit.Stderr) > 0 {
			return sample{}, fmt.Errorf("%w: %s", err, bytes.TrimSpace(exit.Stderr))
		}
		return sample{}, err
	}
	if err := load.check(data); err != nil {
		return sample{}, err
	}
	rss, err := peakRSS(cmd.ProcessState)
	if err != nil && !errors.Is(err, errors.ErrUnsupported) {
		return sample{}, err
	}
	return sample{Elapsed: elapsed, RSS: rss, rssUnsupported: err != nil}, nil
}

func fixtureID(i int) string { return fmt.Sprintf("benchmark-model-%04d", i) }

func seedFixture(ctx context.Context, cache string) (catalog.InventorySource, error) {
	type fixtureModel struct {
		ID      string `json:"id"`
		Family  string `json:"family"`
		Created int64  `json:"created"`
	}
	response := struct {
		Data []fixtureModel `json:"data"`
	}{Data: make([]fixtureModel, fixtureModels)}
	for i := range response.Data {
		response.Data[i] = fixtureModel{fixtureID(i + 1), fixtureFamily, 1_700_000_000 + int64(i)}
	}
	data, err := json.Marshal(response)
	if err != nil {
		return catalog.InventorySource{}, err
	}
	listener, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		return catalog.InventorySource{}, fmt.Errorf("start benchmark inventory fixture: %w", err)
	}
	defer listener.Close()
	server := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/models" {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write(data)
	})}
	go server.Serve(listener)
	defer server.Close()
	source := catalog.InventorySource{
		Endpoint: "http://" + listener.Addr().String() + "/v1/models", Account: "benchmark",
		Provider: "openai", Route: "openai", Format: "openai",
	}
	inventory, err := catalog.Refresh(ctx, cache, source, "")
	if err != nil {
		return catalog.InventorySource{}, fmt.Errorf("seed benchmark inventory: %w", err)
	}
	if len(inventory.Models) != fixtureModels {
		return catalog.InventorySource{}, fmt.Errorf("fixture contains %d models, want %d", len(inventory.Models), fixtureModels)
	}
	return inventory.Source, nil
}

func checkPlan(data []byte) error {
	var p core.Plan
	if err := json.Unmarshal(data, &p); err != nil {
		return fmt.Errorf("decode cached plan: %w", err)
	}
	expectedID := fixtureID(fixtureModels)
	builders := 0
	for _, assignment := range p.Nodes {
		if assignment.Role == "builder" {
			builders++
			if assignment.Model.ID != expectedID {
				return fmt.Errorf("builder resolved %q, want cached model %q", assignment.Model.ID, expectedID)
			}
		}
	}
	if p.Task != fixtureTask || p.Delegated != 7 || builders != 5 {
		return fmt.Errorf("unexpected cached plan with %d delegates and %d builders", p.Delegated, builders)
	}
	return nil
}

func percentiles(samples []sample) (time.Duration, time.Duration) {
	elapsed := make([]time.Duration, len(samples))
	for i, sample := range samples {
		elapsed[i] = sample.Elapsed
	}
	slices.Sort(elapsed)
	at := func(percent int) time.Duration { return elapsed[(len(elapsed)*percent+99)/100-1] }
	return at(50), at(95)
}

func (b benchmark) print(out io.Writer) error {
	p := ui.New(out, ui.Detect(out, os.Getenv, ui.ModeAuto))
	p.Line("%s on %s (%s, %d logical CPUs)", b.Binary, b.Platform, b.Go, b.CPUs)
	if b.Revision != "" {
		p.Print("Revision", b.Revision)
	}
	if len(b.Build) != 0 {
		p.Print("Build settings", strings.Join(b.Build, " "))
	}
	p.Line("Serialized subprocesses including output. First is the first sample of each workload.")
	p.Line("Warm percentiles use nearest rank across %d samples per workload.", len(b.Workloads[0].Warm))
	p.Line("Cached plan uses %d offline models and shape %s with %s counts.\n", b.Inventory, b.Shape, b.CountMode)
	for _, note := range b.Notes {
		p.Print(note)
	}
	rows := make([][]string, 0, len(b.Workloads))
	for _, row := range b.Workloads {
		rss := "unavailable"
		if row.PeakRSS > 0 {
			rss = fmt.Sprintf("%.2f MiB", float64(row.PeakRSS)/(1<<20))
		}
		rows = append(rows, []string{row.Workload,
			row.First.Elapsed.Round(time.Microsecond).String(), row.P50.Round(time.Microsecond).String(),
			row.P95.Round(time.Microsecond).String(), rss})
	}
	p.Table([]string{"Workload", "First", "Warm p50", "Warm p95", "Peak RSS"}, rows)
	return p.Err()
}
