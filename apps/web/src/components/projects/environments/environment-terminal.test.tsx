import { render, waitFor } from "@testing-library/react";
import { afterEach, describe, expect, it, vi } from "vitest";
import { EnvironmentTerminal } from "./environment-terminal";

// Mocks the maintained @xterm/* packages: the component must build its
// terminal from them, not from the deprecated "xterm" ones.
const terminal = vi.hoisted(() => ({
	written: [] as string[],
	type: (_data: string) => {},
}));

vi.mock("@xterm/xterm", () => ({
	Terminal: class {
		rows = 24;
		cols = 80;
		loadAddon() {}
		open() {}
		dispose() {}
		onResize() {}
		onData(listener: (data: string) => void) {
			terminal.type = listener;
			return { dispose() {} };
		}
		write(bytes: Uint8Array) {
			terminal.written.push(new TextDecoder().decode(bytes));
		}
	},
}));
vi.mock("@xterm/addon-fit", () => ({
	FitAddon: class {
		fit() {}
	},
}));
vi.mock("@/lib/environment-api", () => ({
	ENVIRONMENT_HEARTBEAT_INTERVAL_MS: 30_000,
	getTerminalTicket: async () => ({ ws_url: "/terminal/ws" }),
	heartbeatEnvironment: async () => {},
	resolveWsUrl: (url: string) => `ws://localhost${url}`,
}));

class FakeSocket {
	static readonly CONNECTING = 0;
	static readonly OPEN = 1;
	static last: FakeSocket | null = null;
	readyState = FakeSocket.OPEN;
	binaryType = "";
	sent: number[][] = [];
	onopen: (() => void) | null = null;
	onmessage: ((event: { data: ArrayBuffer }) => void) | null = null;
	constructor() {
		FakeSocket.last = this;
	}
	send(frame: Uint8Array) {
		this.sent.push([...frame]);
	}
	close() {}
}

afterEach(() => vi.unstubAllGlobals());

describe("EnvironmentTerminal", () => {
	it("carries the shell's frames to and from the terminal", async () => {
		vi.stubGlobal("WebSocket", FakeSocket);
		// jsdom has none.
		vi.stubGlobal(
			"ResizeObserver",
			class {
				observe() {}
				disconnect() {}
			},
		);
		render(<EnvironmentTerminal projectId="p" environmentId="e" />);

		await waitFor(() => expect(FakeSocket.last?.onmessage).toBeTruthy());
		const socket = FakeSocket.last as FakeSocket;
		socket.onopen?.();
		// The size goes out first: 24 rows, 80 columns.
		expect(socket.sent).toContainEqual([2, 0, 24, 0, 80]);

		socket.onmessage?.({
			data: new Uint8Array([1, 104, 105]).buffer as ArrayBuffer,
		});
		expect(terminal.written).toEqual(["hi"]);

		terminal.type("ls");
		expect(socket.sent).toContainEqual([1, 108, 115]);
	});
});
