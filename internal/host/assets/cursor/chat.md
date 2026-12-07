
## Cursor chat

Choose /ax in Cursor Agent chat or the Cursor CLI. Use the active Cursor model and reasoning variant for `--session-model` and `--session-effort` when the picker confirms them. Start a fresh matching session if the current lead cannot use the required model.

Use Cursor's subagent tool for authorized work. Give each subagent its own assignment and confirm that Cursor can select its requested model and reasoning variant. Keep the plan's exact session budget. Give concurrent writers isolated local worktrees with the planned base revision, and integrate their changes in dependency order.

For each independent review or re-review, start a fresh `ax-read-only-reviewer` subagent with the goal, applicable rules, candidate diff or revision, and relevant checks. Confirm that the active definition has `readonly: true`. When Cursor cannot enforce the reviewer's mode or selection, use a separate fresh Ask session with the required model variant.

Headless `ax` sessions use Ask mode and deny write, shell, web fetch, and MCP tool calls. Cursor's lifecycle hooks use its trusted workspace, user, and team configuration.
