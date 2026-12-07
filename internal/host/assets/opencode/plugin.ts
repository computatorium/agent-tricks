import { spawn } from "node:child_process"
import { accessSync, constants, readFileSync, statSync } from "node:fs"
import { homedir } from "node:os"
import { delimiter, isAbsolute, join } from "node:path"

// OpenCode 2 server events that ax reports, with the Claude Code hook name each is sent as.
// "ax hook on opencode" lists the ones it switched on in ax-hooks.json in the config directory.
const hookEvents = {
  "session.created": { event: "session-start", name: "SessionStart" },
  "session.inbox.enqueued": { event: "prompt", name: "UserPromptSubmit" },
  "session.idle": { event: "stop", name: "Stop" },
  "permission.asked": { event: "input-needed", name: "Notification" },
}

function axBinary() {
  if (process.env.AX_BIN) return process.env.AX_BIN
  const name = process.platform === "win32" ? "ax.exe" : "ax"
  for (const dir of (process.env.PATH ?? "").split(delimiter)) {
    try {
      const file = join(dir, name)
      if (isAbsolute(dir) && (accessSync(file, constants.X_OK), statSync(file).isFile())) return file
    } catch {}
  }
  return join(homedir(), process.platform === "win32" ? "go" : ".local", "bin", name)
}

function configDir() {
  if (process.env.OPENCODE_CONFIG_DIR) return process.env.OPENCODE_CONFIG_DIR
  if (process.env.XDG_CONFIG_HOME && isAbsolute(process.env.XDG_CONFIG_HOME)) return join(process.env.XDG_CONFIG_HOME, "opencode")
  return join(homedir(), ".config", "opencode")
}

// Read on each event, so switching hooks on or off needs no restart.
function hooksEnabled() {
  try {
    const hooks = JSON.parse(readFileSync(join(configDir(), "ax-hooks.json"), "utf8"))?.hooks
    return new Set(Object.entries(hooks ?? {}).filter(([native, entries]) => {
			const event = hookEvents[native]?.event;
			return event && Array.isArray(entries) && entries.some((entry) => {
				const suffix = ` hook run ${event} --host opencode`;
				if (typeof entry?.command !== "string" || !entry.command.endsWith(suffix)) return false;
				return entry.axManaged === true;
			});
		}).map(([native]) => native))
  } catch {
    return new Set()
  }
}

// Start enabled hooks without waiting for the child. Discard its output and ignore launch errors.
function reportHook(binary, event, directory) {
  try {
    const known = hookEvents[event?.type]
    if (!known || !hooksEnabled().has(event.type)) return
    const payload = { session_id: event.data?.sessionID ?? "", cwd: event.location?.directory ?? directory ?? "" }
    if (event.type === "session.inbox.enqueued") {
      if (event.data?.item?.type !== "user") return
      payload.prompt = event.data.item.payload?.text ?? ""
    }
    if (event.type === "permission.asked") {
      payload.message = event.data?.message || `OpenCode asks to ${event.data?.action ?? "continue"}`
    }
    payload.hook_event_name = known.name
    const child = spawn(binary, ["hook", "run", known.event, "--host", "opencode"], { stdio: ["pipe", "ignore", "ignore"], windowsHide: true })
    child.on("error", () => {})
    child.stdin.on("error", () => {})
    child.stdin.end(JSON.stringify(payload))
    child.unref()
  } catch {}
}

export default {
  id: "ax",
  async server() {
    return {}
  },
  async setup(ctx) {
    const controller = new AbortController()
    const binary = axBinary()
    void (async () => {
      try {
        for await (const event of ctx.event.subscribe({ types: Object.keys(hookEvents), signal: controller.signal })) {
          reportHook(binary, event, ctx.location?.directory)
        }
      } catch {}
    })()
    await ctx.command.transform((editor) => {
      editor.add({
        name: "ax",
        description: "Plan or run an ax workflow in this conversation",
        execute: async ({ sessionID, prompt, delivery }) => {
          const session = await ctx.session.get({ sessionID })
          const model = session.model
          const known = model ? `\nCurrent session model is ${model.providerID}/${model.id}.` : ""
          const variant = model?.variant ? ` Current session variant is ${model.variant}.` : ""
          const skills = prompt.skills ?? []
          await ctx.session.prompt({
            ...prompt,
            sessionID,
            text: "Load the installed ax skill and apply its OpenCode instructions." + known + variant + "\n\n" + prompt.text,
            skills: skills.some((skill) => skill.id === "ax") ? skills : [...skills, { id: "ax" }],
            delivery,
          })
        },
      })
    })
    return () => controller.abort()
  },
}
