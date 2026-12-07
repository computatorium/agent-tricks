package host

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"strings"
	"sync"
	"time"

	"agenttricks/internal/failure"
	"agenttricks/internal/process"
)

func Prepare(req Request) (Invocation, error) {
	a, err := lookup(req.Host)
	if err != nil {
		return Invocation{}, err
	}
	return prepare(a, req)
}

func prepare(a adapter, req Request) (Invocation, error) {
	switch {
	case a.RunNote != "":
		return Invocation{}, errors.New(a.RunNote)
	case req.ReadOnly && !a.ReadOnly:
		return Invocation{}, fmt.Errorf("%s cannot start a read-only session through ax", a.Name)
	case !req.ReadOnly && !a.WorkspaceWrite:
		return Invocation{}, fmt.Errorf("%s cannot start a writable session through ax", a.Name)
	case req.Model != "" && !a.Model:
		return Invocation{}, fmt.Errorf("%s cannot select a model through ax", a.Name)
	case req.Effort != "" && !a.Effort:
		return Invocation{}, fmt.Errorf("%s cannot select effort through ax", a.Name)
	case strings.TrimSpace(req.Prompt) == "":
		return Invocation{}, errors.New("host prompt must contain task text")
	}
	for _, param := range []struct{ name, value string }{
		{"model", req.Model}, {"provider", req.Provider}, {"effort", req.Effort},
	} {
		if strings.HasPrefix(param.value, "-") || strings.ContainsAny(param.value, "\x00\r\n") {
			return Invocation{}, fmt.Errorf("invalid %s selection %q", param.name, param.value)
		}
	}
	if req.Dir != "" {
		info, err := os.Stat(req.Dir)
		if err != nil {
			return Invocation{}, fmt.Errorf("host working directory: %w", err)
		}
		if !info.IsDir() {
			return Invocation{}, fmt.Errorf("host working directory %q is not a directory", req.Dir)
		}
	}
	return a.build(req)
}

// checkBudget bounds each pre-launch check (preflight, restriction) separately.
const checkBudget = 20 * time.Second

func Run(ctx context.Context, req Request, out, errOut io.Writer) error {
	a, err := lookup(req.Host)
	if err != nil {
		return err
	}
	inv, err := prepare(a, req)
	if err != nil {
		return err
	}
	binary, err := executable(a)
	if err != nil {
		return failure.NotInstalled(a.DisplayName, a.Binary).Wrapping(err)
	}
	inv, err = checkLaunch(ctx, a, binary, req, inv)
	if inv.Cleanup != nil {
		defer inv.Cleanup()
	}
	if err != nil {
		return err
	}
	if out == nil {
		out = io.Discard
	}
	if errOut == nil {
		errOut = io.Discard
	}
	var outputLock sync.Mutex
	out = lockedWriter{&outputLock, out}
	errOut = lockedWriter{&outputLock, errOut}

	// A decode failure must stop the child, so it runs under its own cancelable context.
	runCtx, stop := context.WithCancel(ctx)
	defer stop()
	cmd := process.Command(runCtx, binary, CommandArgs(a.Name, binary, inv.Args)...)
	cmd.Dir, cmd.Stdin, cmd.Stderr = req.Dir, strings.NewReader(inv.Stdin), errOut
	// AX_HOST names the harness the child runs in, so ax inside it does not guess from other markers.
	cmd.Env = append(append(cmd.Environ(), inv.Env...), "AX_HOST="+a.Name)
	err = execute(ctx, cmd, inv, out, req.OnStart, stop)
	if ctx.Err() != nil {
		return fmt.Errorf("%s: %w", a.Name, ctx.Err())
	}
	if err != nil {
		return fmt.Errorf("%s: %w", a.Name, err)
	}
	return nil
}

// checkLaunch runs the adapter's preflight and restriction. Each gets its own budget: a slow
// preflight must not starve the restriction step.
func checkLaunch(ctx context.Context, a adapter, binary string, req Request, inv Invocation) (Invocation, error) {
	if a.preflight != nil {
		checkCtx, cancel := context.WithTimeout(ctx, checkBudget)
		err := a.preflight(checkCtx, binary, req)
		cancel()
		if err != nil {
			return inv, err
		}
	}
	if a.restrict == nil {
		return inv, nil
	}
	restrictCtx, cancel := context.WithTimeout(ctx, checkBudget)
	defer cancel()
	return a.restrict(restrictCtx, binary, req, inv)
}

// execute starts the child and waits for it, passing its output through the decoder if any.
func execute(ctx context.Context, cmd *exec.Cmd, inv Invocation, out io.Writer, onStart func(), stop func()) error {
	decode := inv.Decode
	if inv.DecodeContext != nil {
		decode = func(in io.Reader, out io.Writer) error { return inv.DecodeContext(ctx, in, out) }
	}
	if decode != nil {
		return runDecoded(ctx, cmd, decode, out, onStart, stop)
	}
	cmd.Stdout = out
	if err := process.Start(cmd); err != nil {
		return err
	}
	if onStart != nil {
		onStart()
	}
	return process.Wait(ctx, cmd)
}

func runDecoded(ctx context.Context, cmd *exec.Cmd, decode func(io.Reader, io.Writer) error, out io.Writer, onStart func(), stop func()) error {
	reader, writer := io.Pipe()
	defer reader.Close()
	defer writer.Close()
	cmd.Stdout = writer
	if err := process.Start(cmd); err != nil {
		return err
	}
	if onStart != nil {
		onStart()
	}
	decoded := make(chan error, 1)
	go func() {
		err := decode(reader, out)
		if err != nil {
			stop()
		}
		_, drainErr := io.Copy(io.Discard, reader)
		decoded <- errors.Join(err, drainErr)
	}()
	wait := process.Wait(ctx, cmd)
	writer.Close()
	return errors.Join(wait, <-decoded)
}

type lockedWriter struct {
	lock *sync.Mutex
	io.Writer
}

func (w lockedWriter) Write(data []byte) (int, error) {
	w.lock.Lock()
	defer w.lock.Unlock()
	return w.Writer.Write(data)
}
