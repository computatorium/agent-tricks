package main

import "agenttricks/internal/record"

// parse reads args against every flag in the table at once, for tests of
// handlers that take options without going through a command row.
func parse(args []string) (options, error) {
	var all command
	for _, c := range allCommands() {
		all.flags = append(all.flags, c.flags...)
	}
	return all.parseArgs(args)
}

func recordState(id, status, host string, plan []byte) record.State {
	return record.State{Runs: []record.Run{{ID: id, Status: status, Host: host, Plan: plan}}}
}
