
## Codex chat

Type $ax, or choose List skills from /skills and select ax.

Pass --session-model and --session-effort when Codex confirms them. If the current session cannot honor a model override, start a new session for the requested model.

Use Codex subagent tools for authorized assignments within the plan's session budget. Record each started agent's ID, assigned work, and confirmed model and reasoning effort. Count fresh reviewer and re-review sessions in the review budget.

Start reviewers without forking the parent conversation. Give them only the goal, repository rules, base and candidate revisions, diff, and relevant checks. Use a new read-only session when the parent session is writable, since Codex subagents inherit its sandbox. Report an unmet requirement if a fresh read-only session is unavailable.

Fresh headless Codex sessions launched by ax disable automatic memory injection and generation, hooks, apps, plugins, and configured MCP servers for that session. Fresh read-only sessions also disable native web search. Codex loads applicable instruction files and exec policy rules.
