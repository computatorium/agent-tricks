---
name: ax
description: Plan, export and run agent teams in the current harness. Use for ax, team shapes such as .x2 and 2x_x5, explicit team sizes, goals, models and prompts.
---

# ax

Keep the task, model choices, checks, and requested phases. Use `ax help COMMAND` for syntax. If ax is outside PATH, try `~/.local/bin/ax` on macOS or Linux, or `~/go/bin/ax.exe` on Windows.

- `.` means this agent. `_` alone means solo. Within a shape, `_` skips a position. `.x2 review` selects two fresh reviewers. `2x_x5` gives each of two leads five workers. For five workers shared by the leads, add `--counts total`. For five agents including the leads, add `--agents 5`. The current agent is outside this count.
- Use `ax plan SHAPE WORKFLOW` for a preview. Use `ax expand SHAPE WORKFLOW --host HOST --existing-session` for a prompt or work in this thread. Pass `--session-model` and `--session-effort` when known. Put options before `--`. Pass the complete task as one literal argument. Preserve quotes, newlines, and shell characters.
- For execution here, dispatch the expanded assignments with the host's delegation tools. Give each child its scope, shared directions, and role instructions. Keep each owner, model, effort, wave, and write boundary. Wait for dependencies and fresh reviews. If a required capability is unavailable, identify it. Use prompt export or fresh-process `ax run` where supported. Execute each assignment once and report actual sessions and check results.
- As lead of an expanded plan, report each assignment with `ax progress RUN ASSIGNMENT running|done|failed|skipped --session ID` (RUN is printed by `ax expand`). After an interruption run `ax progress RUN`: skip what is done and continue the sessions it lists.

`ax usage activity --json`: what other sessions and ax runs are doing.

`ax account list|add|use|status`: several logins per harness. `use NAME` applies from the next launch, so a running session keeps its account. `ax help accounts` has the rest.

Use `ax features` for switches, `ax config keys` for settings, and `ax prompt list` for instruction keys. Use `ax prompt set KEY [--host HOST] [--user] -- TEXT` to change instructions. Use `ax prompt diff` to inspect changes or `ax prompt reset KEY` to inherit instructions. Changes apply to new plans.
