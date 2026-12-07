package main

import (
	"os"

	"agenttricks/internal/login"
)

// launchShim is what ax does when it was started as claude, codex, pi or a
// nickname launcher such as claude-work: start the real harness with the
// chosen account's environment and do nothing else. It reads no settings and
// loads no model data, so it costs a few milliseconds like a hook (R17).
func launchShim(invocation login.Invocation, args []string) error {
	launch, err := login.PrepareLaunch(accountOptions(), login.LaunchRequest{
		Invocation: invocation, Args: args, Environ: os.Environ(), Executable: accountExecutable(),
	})
	if err != nil {
		return err
	}
	return accountExec(launch.Binary, launch.Argv, launch.Env)
}
