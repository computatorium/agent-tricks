import { spawn } from "node:child_process";
import { accessSync, constants, readFileSync, statSync } from "node:fs";
import { homedir } from "node:os";
import { delimiter, isAbsolute, join } from "node:path";
import type { ExtensionAPI } from "@earendil-works/pi-coding-agent";

function axBinary(): string {
	if (process.env.AX_BIN) return process.env.AX_BIN;
	const windows = process.platform === "win32";
	const name = windows ? "ax.exe" : "ax";
	const usable = (file: string): boolean => {
		try {
			accessSync(file, constants.X_OK);
			return statSync(file).isFile();
		} catch {
			return false;
		}
	};
	for (const dir of (process.env.PATH ?? "").split(delimiter)) {
		if (isAbsolute(dir) && usable(join(dir, name))) return join(dir, name);
	}
	return join(homedir(), windows ? "go" : ".local", "bin", name);
}

// Mirrors core.LooksLikeShape in internal/core/shape.go: trimmed, x or X, and only the
// characters digits, ".", "_" and "x". It also needs one digit, "." or "_" so that the built-in
// alias "x" is not read as a shape. internal/host/testdata/shape_cases.json lists the cases
// that both this function and the Go function are tested against (R6).
export function isShape(word: string): boolean {
	const shape = word.trim().toLowerCase();
	return /^[0-9_.x]+$/.test(shape) && /[0-9_.]/.test(shape);
}

function commandArgs(input: string, argvTail = false): string[] {
	const args: string[] = [];
	let index = 0;

	while (index < input.length) {
		while (index < input.length && /\s/.test(input[index])) index++;
		if (index === input.length) break;
		const start = index;
		let word = "";
		let quote = "";

		while (index < input.length) {
			const char = input[index];
			if (!quote && /\s/.test(char)) break;
			if (quote && char === quote) {
				quote = "";
			} else if (!quote && (char === "\"" || char === "'")) {
				quote = char;
			} else {
				const next = input[index + 1];
				if (char === "\\" && next && quote !== "'" &&
					(next === "\"" || (quote === "\"" && next === "\\") || (!quote && (next === "'" || /\s/.test(next))))) {
					word += next;
					index++;
				} else {
					word += char;
				}
			}
			index++;
		}

		if (quote) throw new Error("Close the quoted argument before --.");
		if (!argvTail && input.slice(start, index) === "--") {
			args.push("--", input.slice(index).replace(/^(?:\r\n|\s)/, ""));
			break;
		}
		args.push(word);
	}

	if (args.length === 0) return ["--help"];
	if (isShape(args[0])) args.unshift("plan");
	return args;
}

function beforeTask(args: string[]): string[] {
	const separator = args.indexOf("--");
	return separator < 0 ? args : args.slice(0, separator);
}

function optionIndex(args: string[], flag: string): number {
	return args.findLastIndex((arg) => arg === flag || arg.startsWith(flag + "="));
}

function optionValue(args: string[], flag: string, index: number): string | undefined {
	return args[index] === flag ? args[index + 1] : args[index]?.slice(flag.length + 1);
}

async function resolveAlias(pi: ExtensionAPI, binary: string, cwd: string, args: string[]): Promise<string[] | undefined> {
	const result = await pi.exec(binary, ["alias", "resolve", "--default-host", "pi", "--", ...args], { cwd });
	if (result.code !== 0) {
		throw new Error(terminalText(result.stderr) || "Cannot resolve ax abbreviation. Update ax and reload its Pi integration.");
	}
	const expanded: unknown = JSON.parse(result.stdout);
	if (!Array.isArray(expanded) || !expanded.every((arg) => typeof arg === "string")) {
		throw new Error("Update ax and reload its Pi integration.");
	}
	return expanded.length > 0 ? expanded : undefined;
}

function isResearchCommand(input: string): boolean {
	const rest = input.slice("research".length).trimStart();
	const verb = rest.match(/^\S+/)?.[0] ?? "";
	const afterVerb = rest.slice(verb.length).trimStart();
	const option = /^(?:--?(?:[A-Za-z][\w-]*)(?:[=\s]|$)|--(?:\s|$))/;
	if (option.test(rest) || verb === "search") return true;
	if (verb === "list" || verb === "sources") return afterVerb === "" || option.test(afterVerb);
	if (!["follow", "read", "note", "show"].includes(verb)) return false;
	if (option.test(afterVerb)) return true;
	try {
		const [id, first, second] = commandArgs(afterVerb);
		const next = verb === "read" && /^\d+$/.test(first ?? "") ? second : first;
		return /^(?:latest|[a-f0-9]{24})$/.test(id) && (next === undefined || next.startsWith("-"));
	} catch {
		return false;
	}
}

function positionalIndex(args: string[], start = 1): number {
	for (let i = start; i < args.length && args[i] !== "--"; i++) {
		if (["--host", "--project", "--profile"].includes(args[i])) i++;
		else if (!args[i].startsWith("-")) return i;
	}
	return -1;
}

function hostArgs(args: string[], model?: string, effort?: string): string[] {
	const action = args[0];
	const plan = action === "plan" || action === "expand";
	const verbIndex = positionalIndex(args);
	const verb = args[verbIndex];
	const promptRead = action === "prompt" && ["list", "show", "diff"].includes(verb ?? "list");
	const commandRun = action === "command" && verb === "run";
	if (!plan && action !== "run" && action !== "research" && !promptRead && !commandRun) return args;
	const programIndex = commandRun ? positionalIndex(args, verbIndex + 1) : -1;
	const options = programIndex >= 0 ? args.slice(0, programIndex) : beforeTask(args);
	const find = (flag: string) => optionIndex(options, flag);
	const additions: string[] = [];
	const host = find("--host");
	if (host >= 0) {
		if (optionValue(options, "--host", host)?.trim().toLowerCase() !== "pi") return args;
	} else {
		additions.push("--host", "pi");
	}
	if (plan) {
		if (find("--existing-session") < 0) additions.push("--existing-session");
		if (model && find("--session-model") < 0) additions.push("--session-model", model);
		if (effort && find("--session-effort") < 0) additions.push("--session-effort", effort);
	}
	const split = options.length;
	return [...args.slice(0, split), ...additions, ...args.slice(split)];
}

function terminalText(text: string): string {
	return text.replace(/[\u0000-\u0008\u000b-\u001f\u007f-\u009f]/g, "").trimEnd();
}

// Pi events that ax reports, with the Claude Code hook name each one is sent as. ax hook run
// reads the same JSON fields from every harness.
const hookEvents: Record<string, { event: string; name: string }> = {
	session_start: { event: "session-start", name: "SessionStart" },
	session_shutdown: { event: "session-end", name: "SessionEnd" },
	input: { event: "prompt", name: "UserPromptSubmit" },
	agent_settled: { event: "stop", name: "Stop" },
	ui_prompt_start: { event: "input-needed", name: "Notification" },
	tool_execution_end: { event: "tool", name: "PostToolUse" },
	session_before_compact: { event: "compact", name: "PreCompact" },
};

// hooksEnabled lists the Pi events that "ax hook on pi" switched on. The file is read on each
// event, so switching hooks on or off needs no restart.
function hooksEnabled(): Set<string> {
	try {
		const dir = process.env.PI_CODING_AGENT_DIR || join(homedir(), ".pi", "agent");
		const doc: unknown = JSON.parse(readFileSync(join(dir, "ax-hooks.json"), "utf8"));
		const hooks = (doc as { hooks?: Record<string, unknown> })?.hooks;
		return new Set(Object.entries(hooks ?? {}).filter(([native, entries]) => {
			const event = hookEvents[native]?.event;
			return event && Array.isArray(entries) && entries.some((entry) => {
				const suffix = ` hook run ${event} --host pi`;
				if (typeof entry?.command !== "string" || !entry.command.endsWith(suffix)) return false;
				return entry.axManaged === true;
			});
		}).map(([native]) => native));
	} catch {
		return new Set();
	}
}

// runHook starts the child without waiting for it, discards its output and ignores launch errors.
function runHook(binary: string, native: string, payload: Record<string, unknown>): void {
	try {
		const child = spawn(binary, ["hook", "run", hookEvents[native].event, "--host", "pi"], {
			stdio: ["pipe", "ignore", "ignore"],
			windowsHide: true,
		});
		child.on("error", () => {});
		child.stdin.on("error", () => {});
		child.stdin.end(JSON.stringify({ ...payload, hook_event_name: hookEvents[native].name }));
		child.unref();
	} catch {
		// Ignored on purpose.
	}
}

function registerHooks(pi: ExtensionAPI, binary: string): void {
	const report = (native: string, ctx: any, extra: Record<string, unknown> = {}) => {
		try {
			if (!hooksEnabled().has(native)) return;
			runHook(binary, native, { session_id: ctx?.sessionManager?.getSessionId?.() ?? "", cwd: ctx?.cwd ?? "", ...extra });
		} catch {
			// Ignored on purpose.
		}
	};
	pi.on("session_start", (_event: any, ctx: any) => { report("session_start", ctx); });
	pi.on("session_shutdown", (_event: any, ctx: any) => { report("session_shutdown", ctx); });
	pi.on("input", (event: any, ctx: any) => {
		report("input", ctx, { prompt: typeof event?.text === "string" ? event.text : "" });
	});
	pi.on("agent_settled", (_event: any, ctx: any) => { report("agent_settled", ctx); });
	pi.on("ui_prompt_start", (event: any, ctx: any) => {
		report("ui_prompt_start", ctx, { message: typeof event?.title === "string" && event.title ? event.title : "Pi is waiting for you" });
	});
	pi.on("tool_execution_end", (event: any, ctx: any) => {
		report("tool_execution_end", ctx, { tool_name: typeof event?.toolName === "string" ? event.toolName : "" });
	});
	pi.on("session_before_compact", (_event: any, ctx: any) => { report("session_before_compact", ctx); });
}

export default function (pi: ExtensionAPI) {
	let commands: Set<string> | undefined;
	const binary = axBinary();
	registerHooks(pi, binary);
	pi.registerCommand("ax", {
		description: "Research a question, plan, export, or run a workflow with ax",
		handler: async (input, ctx) => {
			const text = input.trimStart();
			const first = text.match(/^\S+/)?.[0] ?? "";
			try {
				// A freeform research question needs this conversation, including contractions and newlines.
				const researchTask = first === "research" && !isResearchCommand(text);
				if (researchTask) {
					pi.sendUserMessage("/skill:ax " + text, { expandPromptTemplates: true, deliverAs: "followUp" });
					return;
				}
				if (!commands) {
					const result = await pi.exec(binary, ["help", "--json"], { cwd: ctx.cwd });
					if (result.code !== 0) throw new Error(terminalText(result.stderr) || "Cannot read ax commands. Check PATH or AX_BIN.");
					const names: unknown = JSON.parse(result.stdout);
					if (!Array.isArray(names) || !names.every((name) => typeof name === "string"))
						throw new Error("Update ax and reload its Pi integration.");
					commands = new Set(names);
				}
				const local = !first || commands.has(first) || isShape(first) || first.startsWith("-");
				let parsed: string[];
				let parseError: unknown;
				try {
					parsed = commandArgs(input);
				} catch (error) {
					if (local) throw error;
					parseError = error;
					parsed = [first];
				}
				let expanded = local ? parsed : await resolveAlias(pi, binary, ctx.cwd, parsed);
				if (!expanded) {
					if (pi.getCommands().some((command) => command.name === "skill:ax" && command.source === "skill")) {
						pi.sendUserMessage("/skill:ax " + text, { expandPromptTemplates: true, deliverAs: "followUp" });
					} else {
						ctx.ui.notify("Pi could not find the ax skill. Install the Pi integration and run /reload.", "error");
					}
					return;
				}
				if (parseError) throw parseError;
				const verb = expanded[positionalIndex(expanded)];
				const argvTail = expanded[0] === "alias" ||
					(expanded[0] === "command" && verb === "add") ||
					(expanded[0] === "harness" && verb === "native");
				const separator = beforeTask(parsed).length;
				if (argvTail && separator < parsed.length) {
					const tail = commandArgs(input, true).slice(separator + 1);
					expanded = [...expanded.slice(0, -1), ...tail];
				}
				const activeModel = ctx.model ? ctx.model.provider + "/" + ctx.model.id : undefined;
				const args = hostArgs(expanded, activeModel, activeModel ? pi.getThinkingLevel() : undefined);
				ctx.ui.setStatus("ax", "Running ax " + args[0]);
				const result = await pi.exec(binary, args, { cwd: ctx.cwd });
				const output = terminalText([result.stdout, result.stderr].filter(Boolean).join("\n"));
				if (result.truncated) {
					ctx.ui.notify("ax output reached the display limit. Run the command in a terminal to see it in full.", "error");
				} else if (result.code === 0) {
					ctx.ui.notify(output || "ax finished.", "info");
				} else if (result.code === 127) {
					ctx.ui.notify("Cannot start ax. Put it on PATH or set AX_BIN to the executable path.", "error");
				} else {
					ctx.ui.notify(output || "ax exited with status " + result.code + ".", "error");
				}
			} catch (error) {
				ctx.ui.notify(error instanceof Error ? error.message : String(error), "error");
			} finally {
				ctx.ui.setStatus("ax", undefined);
			}
		},
	});
}
