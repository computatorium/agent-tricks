import assert from "node:assert/strict";
import test from "node:test";
import { chmodSync, mkdirSync, mkdtempSync, readFileSync, readdirSync, rmSync, writeFileSync } from "node:fs";
import { tmpdir } from "node:os";
import { join } from "node:path";
import plugin from "./assets/opencode/plugin.ts";

async function until(check) {
	for (let i = 0; i < 100; i++) {
		const value = check();
		if (value) return value;
		await new Promise((done) => setTimeout(done, 50));
	}
	return undefined;
}

function fixture(enabled) {
	const dir = mkdtempSync(join(tmpdir(), "ax-oc-hooks-"));
	const log = join(dir, "calls");
	mkdirSync(log);
	const bin = join(dir, "ax-fake");
	writeFileSync(bin, `#!/bin/sh\n{ echo "$@"; cat; } > "${log}/$$.tmp" && mv "${log}/$$.tmp" "${log}/$$.txt"\n`);
	chmodSync(bin, 0o755);
	if (enabled) {
		const events = {"session.created": "session-start", "session.inbox.enqueued": "prompt", "session.idle": "stop", "permission.asked": "input-needed"};
		const hooks = { "session.inbox.enqueued": [{ command: "'/opt/other/ax' hook run prompt --host opencode" }], ...Object.fromEntries(enabled.map((name) => [name, [{ type: "command", axManaged: true, command: `'ax' hook run ${events[name]} --host opencode` }]])) };
		writeFileSync(join(dir, "ax-hooks.json"), JSON.stringify({ version: 1, hooks }));
	}
	const saved = { AX_BIN: process.env.AX_BIN, OPENCODE_CONFIG_DIR: process.env.OPENCODE_CONFIG_DIR };
	process.env.AX_BIN = bin;
	process.env.OPENCODE_CONFIG_DIR = dir;
	const restore = () => {
		for (const [key, value] of Object.entries(saved)) value === undefined ? delete process.env[key] : (process.env[key] = value);
		rmSync(dir, { recursive: true, force: true });
	};
	return { dir, log, restore };
}

async function start(events, types = []) {
	let signal;
	let commands = 0;
	const cleanup = await plugin.setup({
		location: { directory: "/project" },
		event: { subscribe: (options) => { signal = options; types.push(...(options.types ?? [])); return (async function* () { yield* events; })(); } },
		command: { transform: async () => { commands++; } },
	});
	assert.equal(commands, 1, "the /ax command is still registered");
	assert.equal(typeof cleanup, "function");
	return { signal, cleanup };
}

const events = [
	{ type: "session.created", data: { sessionID: "ses_1" }, location: { directory: "/project dir" } },
	{ type: "session.inbox.enqueued", data: { sessionID: "ses_1", item: { type: "user", payload: { text: "fix it" } } } },
	{ type: "session.inbox.enqueued", data: { sessionID: "ses_1", item: { type: "synthetic", payload: { text: "ignore" } } } },
	{ type: "permission.asked", data: { sessionID: "ses_1", action: "edit", resources: ["a"] } },
	{ type: "session.idle", data: { sessionID: "ses_1" } },
	{ type: "session.deleted", data: { sessionID: "ses_1" } },
];

test("hooks send Claude Code field names to ax hook run without blocking", { skip: process.platform === "win32" }, async () => {
	const { log, restore } = fixture(["session.created", "session.inbox.enqueued", "session.idle", "permission.asked"]);
	try {
		const types = [];
		const { cleanup } = await start(events, types);
		assert.deepEqual(types.sort(), ["permission.asked", "session.created", "session.idle", "session.inbox.enqueued"]);
		const calls = await until(() => {
			const files = readdirSync(log).filter((name) => name.endsWith(".txt"));
			return files.length === 4 ? files.map((name) => readFileSync(join(log, name), "utf8")) : undefined;
		});
		assert.ok(calls, "four hook calls (the synthetic item and the deleted session are not reported)");
		const byArgs = Object.fromEntries(calls.map((call) => [call.slice(0, call.indexOf("\n")), JSON.parse(call.slice(call.indexOf("\n") + 1))]));
		assert.deepEqual(byArgs["hook run session-start --host opencode"], { session_id: "ses_1", cwd: "/project dir", hook_event_name: "SessionStart" });
		assert.deepEqual(byArgs["hook run prompt --host opencode"], { session_id: "ses_1", cwd: "/project", prompt: "fix it", hook_event_name: "UserPromptSubmit" });
		assert.deepEqual(byArgs["hook run stop --host opencode"], { session_id: "ses_1", cwd: "/project", hook_event_name: "Stop" });
		assert.deepEqual(byArgs["hook run input-needed --host opencode"], { session_id: "ses_1", cwd: "/project", message: "OpenCode asks to edit", hook_event_name: "Notification" });
		cleanup();
	} finally {
		restore();
	}
});

test("hooks are silent when off, when ax is missing, and when the file is broken", { skip: process.platform === "win32" }, async () => {
	const { dir, log, restore } = fixture(["session.idle"]);
	try {
		await start(events);
		assert.ok(await until(() => readdirSync(log).some((name) => name.endsWith(".txt"))), "the switched-on event ran");
		await new Promise((done) => setTimeout(done, 400));
		assert.deepEqual(readdirSync(log).map((name) => name.replace(/^\d+/, "n")), ["n.txt"], "only the switched-on event ran");
		process.env.AX_BIN = join(tmpdir(), "no-such-ax-binary");
		await start(events);
		writeFileSync(join(dir, "ax-hooks.json"), "{broken");
		await start(events);
	} finally {
		restore();
	}
});
