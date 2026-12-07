import assert from "node:assert/strict";
import test from "node:test";
import { chmodSync, mkdirSync, mkdtempSync, readFileSync, readdirSync, rmSync, writeFileSync } from "node:fs";
import { tmpdir } from "node:os";
import { basename, delimiter, dirname, join } from "node:path";
import configure, { isShape } from "./pi_extension.ts";

function resolve(...args) {
	return ["alias", "resolve", "--default-host", "pi", "--", ...args];
}

function fixture(aliases = {}, expectedBinary = process.env.AX_BIN, aliasManagement = true) {
	const calls = [];
	const prompts = [];
	let handler;
	configure({
		on() {},
		registerCommand(name, command) {
			assert.equal(name, "ax");
			handler = command.handler;
		},
		getCommands: () => [{ name: "skill:ax", source: "skill" }],
		getThinkingLevel: () => "medium",
		async exec(binary, args, { cwd }) {
			if (expectedBinary) assert.equal(binary, expectedBinary);
			else assert.match(basename(binary), /^ax(?:\.exe)?$/);
			assert.equal(cwd, "/worktree with spaces");
			calls.push(args);
			const builtins = ["help", "version", "lang", "prompt", "command", "harness", "paths", "features", "alias", "plan", "expand", "run", "research", "new-command"];
			if (args[0] === "alias" && args[1] === "resolve") {
				let expanded = args.slice(5);
				while (Object.hasOwn(aliases, expanded[0])) {
					expanded = [...aliases[expanded[0]], ...expanded.slice(1)];
				}
				return { code: 0, stdout: JSON.stringify(builtins.includes(expanded[0]) ? expanded : []), stderr: "" };
			}
			if (args[0] === "alias" && !aliasManagement) {
				return { code: 1, stdout: "", stderr: "alias is disabled" };
			}
			const stdout = args[0] === "help" && args[1] === "--json" ? JSON.stringify(builtins) : "command reply";
			return { code: 0, stdout, stderr: "" };
		},
		sendUserMessage: (text, options) => prompts.push({ text, options }),
	});
	const context = {
		cwd: "/worktree with spaces",
		model: { provider: "openai", id: "gpt-6-luna" },
		ui: {
			setStatus() {},
			notify(text, level) { assert.notEqual(level, "error", text); },
		},
	};
	return { calls, prompts, run: (input) => handler(input, context) };
}

test("dispatches built-in and chained aliases with the current Pi session", async () => {
	const pi = fixture({ p: ["plan"], x: ["expand"], rr: ["p", ".x2", "review"] });
	const task = '@file ${literal} "quoted text"';
	const session = [
		"--host", "pi", "--existing-session", "--session-model", "openai/gpt-6-luna",
		"--session-effort", "medium", "--", task,
	];
	await pi.run("p .x2 review -- " + task);
	await pi.run("x .x2 review -- " + task);
	await pi.run('rr --profile "A profile" -- ' + task);
	assert.deepEqual(pi.calls, [
		["help", "--json"],
		resolve("p", ".x2", "review", "--", task), ["plan", ".x2", "review", ...session],
		resolve("x", ".x2", "review", "--", task), ["expand", ".x2", "review", ...session],
		resolve("rr", "--profile", "A profile", "--", task),
		["plan", ".x2", "review", "--profile", "A profile", ...session],
	]);
	assert.deepEqual(pi.prompts, []);
});

test("routes language commands and prompt reads and writes directly", async () => {
	const pi = fixture();
	await pi.run("lang list");
	await pi.run("version");
	await pi.run("prompt list");
	await pi.run("prompt show reviewer --host codex");
	await pi.run("prompt reset reviewer");
	assert.deepEqual(pi.calls, [
		["help", "--json"],
		["lang", "list"],
		["version"],
		["prompt", "list", "--host", "pi"],
		["prompt", "show", "reviewer", "--host", "codex"],
		["prompt", "reset", "reviewer"],
	]);
	assert.deepEqual(pi.prompts, []);
});

test("keeps freeform phrasing in the current thread", async () => {
	const pi = fixture();
	const text = "do this with 2x_x5 and don't guess";
	await pi.run(text);
	assert.deepEqual(pi.calls, [["help", "--json"], resolve("do")]);
	assert.deepEqual(pi.prompts, [{
		text: "/skill:ax " + text,
		options: { expandPromptTemplates: true, deliverAs: "followUp" },
	}]);
});

test("keeps a natural research question and its active conversation together", async () => {
	const pi = fixture();
	const question = "research what's the cheapest way to test this?\nKeep the original constraints.";
	await pi.run(question);
	assert.deepEqual(pi.calls, []);
	assert.deepEqual(pi.prompts, [{
		text: "/skill:ax " + question,
		options: { expandPromptTemplates: true, deliverAs: "followUp" },
	}]);
});

test("reads new CLI commands and registers executable arguments literally", async () => {
	const pi = fixture();
	await pi.run("new-command show");
	await pi.run("features");
	await pi.run("paths --json");
	await pi.run("command add report -- report-tool --format 'hello world'");
	await pi.run("command run report -- keep $literal 'as is'");
	await pi.run("command run report --host literal -- weekly");
	assert.deepEqual(pi.calls, [
		["help", "--json"], ["new-command", "show"], ["features"], ["paths", "--json"],
		["command", "add", "report", "--", "report-tool", "--format", "hello world"],
		["command", "run", "--host", "pi", "report", "--", "keep $literal 'as is'"],
		["command", "run", "--host", "pi", "report", "--host", "literal", "--", "weekly"],
	]);
	assert.deepEqual(pi.prompts, []);
});

test("passes native executable arguments separately from task text", async () => {
	const pi = fixture({ codexhelp: ["harness", "native", "codex"] });
	await pi.run('harness native codex -- exec --help "file with spaces"');
	await pi.run("codexhelp -- exec --help");
	const text = '@file $(literal) "quotes"  keep spacing';
	await pi.run("2_x_5 review -- " + text);
	await pi.run("2x_x5 review -- " + text);
	const args = [
		"review", "--host", "pi", "--existing-session", "--session-model", "openai/gpt-6-luna",
		"--session-effort", "medium", "--", text,
	];
	assert.deepEqual(pi.calls, [
		["help", "--json"],
		["harness", "native", "codex", "--", "exec", "--help", "file with spaces"],
		resolve("codexhelp", "--", "exec --help"), ["harness", "native", "codex", "--", "exec", "--help"],
		["plan", "2_x_5", ...args],
		["plan", "2x_x5", ...args],
	]);
	assert.deepEqual(pi.prompts, []);
});

test("finds the setup binary when the GUI omits it from PATH", async () => {
	const root = mkdtempSync(join(tmpdir(), "ax pi home "));
	const home = process.platform === "win32" ? "USERPROFILE" : "HOME";
	const snapshot = Object.fromEntries([home, "PATH", "AX_BIN"].map((key) => [key, process.env[key]]));
	try {
		const binary = process.platform === "win32" ? join(root, "go", "bin", "ax.exe") : join(root, ".local", "bin", "ax");
		mkdirSync(dirname(binary), { recursive: true });
		writeFileSync(binary, "", { mode: 0o700 });
		process.env[home] = root;
		process.env.PATH = "";
		delete process.env.AX_BIN;
		const pi = fixture({}, binary);
		await pi.run("version");
		assert.deepEqual(pi.calls, [["help", "--json"], ["version"]]);
		const pathBinary = join(root, "editor tools", basename(binary));
		mkdirSync(dirname(pathBinary));
		writeFileSync(pathBinary, "", { mode: 0o700 });
		process.env.PATH = ["untrusted-relative-bin", dirname(pathBinary)].join(delimiter);
		await fixture({}, pathBinary).run("version");
	} finally {
		for (const [key, value] of Object.entries(snapshot)) {
			if (value === undefined) delete process.env[key];
			else process.env[key] = value;
		}
		rmSync(root, { recursive: true, force: true });
	}
});

test("uses configured abbreviations when alias management is disabled", async () => {
	const pi = fixture({ rr: ["plan", ".x2", "review"] }, undefined, false);
	await pi.run("rr -- review these changes");
	assert.deepEqual(pi.calls, [
		["help", "--json"], resolve("rr", "--", "review these changes"),
		[
			"plan", ".x2", "review", "--host", "pi", "--existing-session",
			"--session-model", "openai/gpt-6-luna", "--session-effort", "medium", "--", "review these changes",
		],
	]);
	assert.deepEqual(pi.prompts, []);
});

test("binds uppercase and lowercase Pi hosts to the same active session", async () => {
	const pi = fixture();
	await pi.run("plan .x2 review --host PI -- inspect");
	await pi.run("plan .x2 review --host pi -- inspect");
	await pi.run("expand .x2 review --host=PI -- inspect");
	const binding = ["--existing-session", "--session-model", "openai/gpt-6-luna", "--session-effort", "medium", "--", "inspect"];
	assert.deepEqual(pi.calls, [
		["help", "--json"], ["plan", ".x2", "review", "--host", "PI", ...binding],
		["plan", ".x2", "review", "--host", "pi", ...binding],
		["expand", ".x2", "review", "--host=PI", ...binding],
	]);
});

test("preserves a doubled trailing backslash inside a quoted native argument", async () => {
	const pi = fixture();
	await pi.run(String.raw`harness native codex -- exec "C:\with spaces\\"`);
	assert.deepEqual(pi.calls, [
		["help", "--json"], ["harness", "native", "codex", "--", "exec", "C:\\with spaces\\"],
	]);
});

test("defaults direct research teams to Pi and preserves explicit hosts", async () => {
	const pi = fixture();
	await pi.run("research --agents 3 -- incremental parsing");
	await pi.run("research search --agents=3 --host codex -- incremental parsing");
	assert.deepEqual(pi.calls, [
		["help", "--json"],
		["research", "--agents", "3", "--host", "pi", "--", "incremental parsing"],
		["research", "search", "--agents=3", "--host", "codex", "--", "incremental parsing"],
	]);
	assert.deepEqual(pi.prompts, []);
});

test("routes natural research verbs and explicit saved-brief commands", async () => {
	const pi = fixture();
	const question = "research list the tradeoffs in this design";
	await pi.run(question);
	await pi.run("research list");
	await pi.run('research show "latest"');
	assert.deepEqual(pi.calls, [
		["help", "--json"], ["research", "list", "--host", "pi"],
		["research", "show", "latest", "--host", "pi"],
	]);
	assert.deepEqual(pi.prompts, [{
		text: "/skill:ax " + question,
		options: { expandPromptTemplates: true, deliverAs: "followUp" },
	}]);
});

test("treats shapes like the Go parser: trimmed and case-insensitive", async () => {
	const pi = fixture();
	await pi.run("  .X2 review -- task");
	const plan = pi.calls.find((call) => call[0] === "plan");
	assert.deepEqual(plan.slice(0, 3), ["plan", ".X2", "review"]);
});

test("shape detection agrees with the cases the Go side is tested against", () => {
	const cases = JSON.parse(readFileSync(new URL("./testdata/shape_cases.json", import.meta.url), "utf8"));
	assert.ok(cases.length > 0);
	for (const { input, shape } of cases) assert.equal(isShape(input), shape, JSON.stringify(input));
});

async function until(check) {
	for (let i = 0; i < 100; i++) {
		const value = check();
		if (value) return value;
		await new Promise((done) => setTimeout(done, 50));
	}
	return undefined;
}

function hookFixture(enabled) {
	const dir = mkdtempSync(join(tmpdir(), "ax-pi-hooks-"));
	const log = join(dir, "calls");
	mkdirSync(log);
	const bin = join(dir, "ax-fake");
	writeFileSync(bin, `#!/bin/sh\n{ echo "$@"; cat; } > "${log}/$$.tmp" && mv "${log}/$$.tmp" "${log}/$$.txt"\n`);
	chmodSync(bin, 0o755);
	if (enabled) {
		const events = {"session_start": "session-start", "session_shutdown": "session-end", "input": "prompt", "agent_settled": "stop", "ui_prompt_start": "input-needed", "tool_execution_end": "tool", "session_before_compact": "compact"};
		const hooks = { "input": [{ command: "'/opt/other/ax' hook run prompt --host pi" }], ...Object.fromEntries(enabled.map((name) => [name, [{ type: "command", axManaged: true, command: `'ax' hook run ${events[name]} --host pi` }]])) };
		writeFileSync(join(dir, "ax-hooks.json"), JSON.stringify({ version: 1, hooks }));
	}
	const saved = { AX_BIN: process.env.AX_BIN, PI_CODING_AGENT_DIR: process.env.PI_CODING_AGENT_DIR };
	process.env.AX_BIN = bin;
	process.env.PI_CODING_AGENT_DIR = dir;
	const handlers = {};
	configure({ on: (name, fn) => { handlers[name] = fn; }, registerCommand() {} });
	const restore = () => {
		for (const [key, value] of Object.entries(saved)) value === undefined ? delete process.env[key] : (process.env[key] = value);
		rmSync(dir, { recursive: true, force: true });
	};
	return { handlers, log, restore };
}

test("hooks run ax hook run with Claude Code field names and never block", { skip: process.platform === "win32" }, async () => {
	const all = ["session_start", "session_shutdown", "input", "agent_settled", "ui_prompt_start", "tool_execution_end", "session_before_compact"];
	const { handlers, log, restore } = hookFixture(all);
	try {
		const ctx = { cwd: "/work dir", sessionManager: { getSessionId: () => "sess-1" } };
		assert.deepEqual(Object.keys(handlers).sort(), [...all].sort());
		assert.equal(handlers.session_start({ reason: "startup" }, ctx), undefined);
		assert.equal(handlers.input({ text: "fix the bug", source: "interactive" }, ctx), undefined);
		handlers.agent_settled({ aborted: false }, ctx);
		handlers.ui_prompt_start({ kind: "confirm", title: "Delete it?" }, ctx);
		assert.equal(handlers.tool_execution_end({ toolName: "read", result: { content: "private" } }, ctx), undefined);
		assert.equal(handlers.session_before_compact({ preparation: { messagesToSummarize: ["private"] } }, ctx), undefined);
		handlers.session_shutdown({ reason: "quit" }, ctx);
		const calls = await until(() => {
			const files = readdirSync(log).filter((name) => name.endsWith(".txt"));
			return files.length === all.length ? files.map((name) => readFileSync(join(log, name), "utf8")) : undefined;
		});
		assert.ok(calls, "all configured hook calls");
		const byEvent = Object.fromEntries(calls.map((call) => {
			const [args, body] = [call.slice(0, call.indexOf("\n")), call.slice(call.indexOf("\n") + 1)];
			return [args, JSON.parse(body)];
		}));
		const base = { session_id: "sess-1", cwd: "/work dir" };
		assert.deepEqual(byEvent["hook run prompt --host pi"], { ...base, prompt: "fix the bug", hook_event_name: "UserPromptSubmit" });
		assert.deepEqual(byEvent["hook run input-needed --host pi"], { ...base, message: "Delete it?", hook_event_name: "Notification" });
		assert.deepEqual(byEvent["hook run session-start --host pi"], { ...base, hook_event_name: "SessionStart" });
		assert.deepEqual(byEvent["hook run session-end --host pi"], { ...base, hook_event_name: "SessionEnd" });
		assert.deepEqual(byEvent["hook run stop --host pi"], { ...base, hook_event_name: "Stop" });
		assert.deepEqual(byEvent["hook run tool --host pi"], { ...base, tool_name: "read", hook_event_name: "PostToolUse" });
		assert.deepEqual(byEvent["hook run compact --host pi"], { ...base, hook_event_name: "PreCompact" });
	} finally {
		restore();
	}
});

test("hooks stay silent when switched off, for a missing binary and for a broken file", { skip: process.platform === "win32" }, async () => {
	const { handlers, log, restore } = hookFixture(["stop-only"]);
	try {
		handlers.session_start({}, { cwd: "/w" });
		handlers.input({ text: "hi" }, { cwd: "/w" });
		handlers.tool_execution_end({ toolName: "read" }, { cwd: "/w" });
		handlers.session_before_compact({}, { cwd: "/w" });
		await new Promise((done) => setTimeout(done, 300));
		assert.deepEqual(readdirSync(log), []);
		process.env.AX_BIN = join(tmpdir(), "no-such-ax-binary");
		writeFileSync(join(process.env.PI_CODING_AGENT_DIR, "ax-hooks.json"), "{not json");
		handlers.session_start({}, { cwd: "/w" });
	} finally {
		restore();
	}
});
