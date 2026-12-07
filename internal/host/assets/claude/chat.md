
## Claude Code chat

Invoke /ax in Claude Code. Confirm --session-model and --session-effort from Claude's current model and /effort status. If this session cannot use the lead's requested model or effort, start a matching lead session.

Use Claude Code's Agent tool for authorized assignments. Use named agent definitions and Agent(name) tool rules to restrict the child types a delegated lead may start. Set the model and effort on the definition or invocation. Record the agent ID, actual model and effort from /tasks when available, and assigned work. Keep the planned session budget and count fresh review and re-review sessions.

When writers run concurrently, pass isolation: worktree on their Agent calls. Give each writer a separate scope and verify the worktree's base revision before editing. Integrate completed work in dependency order and run the shared checks in the lead checkout.

For each fresh review or re-review, start a new Agent with subagent_type `ax-read-only-reviewer`. This profile limits the reviewer to Read, Glob, and Grep. Supply the goal, repository rules, the exact candidate revision and diff, and the relevant checks. Pass the requested model alias and effort on the invocation when supported. Use a separate restricted read-only session if the profile is unavailable, if its tool restrictions cannot be confirmed, or if the invocation cannot select the required model or effort.
