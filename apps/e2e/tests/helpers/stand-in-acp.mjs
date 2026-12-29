// A stand-in coding CLI speaking ACP on stdio, for the `paca agent bridge`
// specs: there is no model, it answers every prompt with the same line. What it
// is sent goes to the file named by its argument.
import { appendFileSync } from "node:fs";
import { createInterface } from "node:readline";

const [, , log] = process.argv;
const send = (message) =>
	process.stdout.write(`${JSON.stringify({ jsonrpc: "2.0", ...message })}\n`);

const say = (sessionId, text) =>
	send({
		method: "session/update",
		params: {
			sessionId,
			update: {
				sessionUpdate: "agent_message_chunk",
				content: { type: "text", text },
			},
		},
	});

let held;
let asking;

createInterface({ input: process.stdin }).on("line", (line) => {
	const { id, method, params, result } = JSON.parse(line);
	if (log) appendFileSync(log, `${line}\n`);
	if (id === "ask" && method === undefined) {
		// The answer to the permission request below.
		const { outcome, optionId } = result.outcome;
		say(asking.sessionId, `The answer was: ${optionId ?? outcome}.`);
		const stopReason = outcome === "cancelled" ? "cancelled" : "end_turn";
		send({ id: asking.id, result: { stopReason } });
		asking = undefined;
	} else if (method === "initialize") {
		// With STAND_IN_SIGN_IN set it has an account to sign in to, for
		// `paca agent auth`.
		const authMethods = process.env.STAND_IN_SIGN_IN
			? [{ id: "claude-ai-login", name: "Claude account" }]
			: [];
		send({
			id,
			result: { protocolVersion: 1, agentCapabilities: {}, authMethods },
		});
	} else if (method === "session/new") {
		send({ id, result: { sessionId: "stand-in" } });
	} else if (
		method === "session/prompt" &&
		JSON.stringify(params.prompt).includes("Wait for me")
	) {
		held = id; // a turn that goes on until it is stopped
	} else if (
		method === "session/prompt" &&
		JSON.stringify(params.prompt).includes("Ask me first")
	) {
		asking = { id, sessionId: params.sessionId };
		send({
			id: "ask",
			method: "session/request_permission",
			params: {
				sessionId: params.sessionId,
				toolCall: {
					toolCallId: "call-1",
					title: "Remove the old build",
					rawInput: { command: "rm -rf build" },
				},
				options: [
					{ optionId: "yes", name: "Allow once", kind: "allow_once" },
					{ optionId: "no", name: "Reject", kind: "reject_once" },
				],
			},
		});
	} else if (method === "session/cancel" && held !== undefined) {
		send({ id: held, result: { stopReason: "cancelled" } });
		held = undefined;
	} else if (method === "session/prompt") {
		say(params.sessionId, "Hello from the stand-in coding CLI.");
		send({ id, result: { stopReason: "end_turn" } });
	} else if (id !== undefined) {
		send({ id, result: {} });
	}
});
