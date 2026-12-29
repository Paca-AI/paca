import { act, fireEvent, render, screen } from "@testing-library/react";
import { afterEach, describe, expect, it, vi } from "vitest";
import { type ChatPermissions, ChatProvider } from "./chat-context";
import { PermissionRequestCard } from "./permission-request-card";
import type { ChatPermissionPart } from "./types";

const PART: ChatPermissionPart = {
	type: "permission",
	requestId: "r1",
	title: "Remove build",
	kind: "delete",
	command: "rm -rf build",
	input: '{ "sandbox": false }',
	rest: '[{ "type": "resource_link" }]',
	text: "The old build is in the way.",
	paths: ["/repo/build"],
	options: [
		{ optionId: "yes", name: "Allow once", kind: "allow_once" },
		{ optionId: "no", name: "Reject", kind: "reject_once" },
	],
};

function renderCard({
	part = {},
	isRunning = true,
	...permissions
}: {
	part?: Partial<ChatPermissionPart>;
	isRunning?: boolean;
} & Partial<ChatPermissions> = {}) {
	const answer = vi.fn(() => Promise.resolve());
	const value = {
		isRunning,
		lastMessageId: "m",
		send: () => {},
		permissions: {
			canAnswer: true,
			answer,
			nameOf: (id: string) => (id === "member-1" ? "Ada" : undefined),
			...permissions,
		},
	};
	render(
		<ChatProvider value={value}>
			<PermissionRequestCard part={{ ...PART, ...part }} />
		</ChatProvider>,
	);
	return answer;
}

const allow = () => screen.getByRole("button", { name: "Allow once" });

describe("PermissionRequestCard", () => {
	afterEach(() => vi.useRealTimers());

	it("shows all the request says, and sends the chosen option", async () => {
		const answer = renderCard();
		expect(
			screen.getByRole("region", { name: "Permission needed: Remove build" }),
		).toBeInTheDocument();
		expect(screen.getByText("$ rm -rf build")).toBeInTheDocument();
		expect(screen.getByText("delete")).toBeInTheDocument();
		expect(screen.getByText('{ "sandbox": false }')).toBeInTheDocument();
		expect(
			screen.getByText('[{ "type": "resource_link" }]'),
		).toBeInTheDocument();
		expect(
			screen.getByText("The old build is in the way."),
		).toBeInTheDocument();
		expect(screen.getByText("/repo/build")).toBeInTheDocument();

		await act(async () =>
			fireEvent.click(screen.getByRole("button", { name: "Reject" })),
		);
		expect(answer).toHaveBeenCalledExactlyOnceWith("r1", "no");
		expect(screen.getByRole("region")).toHaveFocus();
	});

	it("shows a file change next to the command, not instead of it", () => {
		renderCard({
			part: {
				artifact: { diffs: [{ path: "a.txt", oldText: "a", newText: "b" }] },
			},
		});
		expect(screen.getByText("a.txt")).toBeInTheDocument();
		expect(screen.getByText("$ rm -rf build")).toBeInTheDocument();
	});

	it("writes out characters that could disguise the request", () => {
		renderCard({
			part: {
				title: "List\u202e files",
				command: "ls\u200b\r; rm -rf ~\n\tls",
				input: "a\u3164b\ufe0fc\u2800d",
				paths: ["/repo/\u2066a"],
			},
		});
		expect(
			screen.getByText("a\\u{3164}b\\u{fe0f}c\\u{2800}d"),
		).toBeInTheDocument();
		expect(screen.getByRole("region")).toHaveAccessibleName(
			"Permission needed: List\\u{202e} files",
		);
		expect(screen.getByText(/^\$ ls/).textContent).toBe(
			"$ ls\\u{200b}\\u{d}; rm -rf ~\n\tls",
		);
		expect(screen.getByText("/repo/\\u{2066}a")).toBeInTheDocument();
	});

	it("says so when the request has no details", () => {
		renderCard({
			part: {
				title: "",
				text: "",
				command: "",
				input: "",
				rest: "",
				paths: [],
			},
		});
		expect(
			screen.getByRole("region", { name: "Permission needed" }),
		).toHaveTextContent("The coding CLI gave no details about this action.");
	});

	it("can be answered again when the agent's computer does not confirm", async () => {
		vi.useFakeTimers();
		renderCard();
		await act(async () => fireEvent.click(allow()));
		expect(allow()).toBeDisabled();
		expect(screen.getByRole("status")).toHaveTextContent(/^Answer sent\./);

		await act(async () => vi.advanceTimersByTime(5000));
		expect(allow()).toBeEnabled();
		expect(screen.getByRole("status")).toHaveTextContent(/^Answer sent\./);
	});

	it("can be answered again at once when the answer was refused", async () => {
		renderCard({ answer: () => Promise.reject(new Error("409")) });
		await act(async () => fireEvent.click(allow()));
		expect(allow()).toBeEnabled();
		expect(screen.getByRole("status")).toBeEmptyDOMElement();
	});

	it("offers no buttons to someone who may only watch", () => {
		renderCard({ canAnswer: false });
		expect(screen.queryByRole("button")).not.toBeInTheDocument();
		expect(screen.getByRole("status")).toHaveTextContent(
			"Someone with permission to reply here can answer this.",
		);
	});

	it.each([
		[
			"who chose what",
			{ type: "selected", optionId: "yes", answeredBy: "member-1" },
			"Ada chose “Allow once”.",
		],
		[
			"the answer alone when the name is not known",
			{ type: "selected", optionId: "yes", answeredBy: "member-2" },
			"Answered: “Allow once”.",
		],
		[
			"that nobody answered",
			{ type: "cancelled" },
			"Closed without an answer.",
		],
	] as const)("says %s once it is resolved", (_, outcome, text) => {
		renderCard({ part: { outcome } });
		expect(screen.queryByRole("button")).not.toBeInTheDocument();
		expect(screen.getByRole("status")).toHaveTextContent(text);
	});

	it("is closed when the turn is over, even without an outcome", () => {
		renderCard({ isRunning: false });
		expect(screen.queryByRole("button")).not.toBeInTheDocument();
		expect(screen.getByRole("status")).toHaveTextContent(
			"Closed without an answer.",
		);
	});
});
