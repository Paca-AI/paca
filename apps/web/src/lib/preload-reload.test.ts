import {
	afterEach,
	beforeAll,
	beforeEach,
	describe,
	expect,
	it,
	vi,
} from "vitest";

import { installPreloadErrorReload } from "./preload-reload";

const reload = vi.fn();

function failChunk() {
	window.dispatchEvent(new Event("vite:preloadError", { cancelable: true }));
}

describe("installPreloadErrorReload", () => {
	beforeAll(() => installPreloadErrorReload());

	beforeEach(() => {
		vi.useFakeTimers();
		// Past whatever the previous test left behind.
		vi.setSystemTime(Date.now() + 3_600_000);
		sessionStorage.clear();
		reload.mockClear();
		vi.stubGlobal("location", { ...window.location, reload });
	});

	afterEach(() => {
		vi.unstubAllGlobals();
	});

	it("reloads once when a chunk fails to load", () => {
		failChunk();
		failChunk();
		expect(reload).toHaveBeenCalledTimes(1);
	});

	it("does not reload a page that is being left", () => {
		window.dispatchEvent(new Event("beforeunload"));
		failChunk();
		expect(reload).not.toHaveBeenCalled();
	});

	it("does not reload after pagehide, where beforeunload never fired", () => {
		window.dispatchEvent(new Event("pagehide"));
		failChunk();
		expect(reload).not.toHaveBeenCalled();
	});

	it("reloads again if the page was never left after all", () => {
		window.dispatchEvent(new Event("beforeunload"));
		vi.advanceTimersByTime(11_000);
		failChunk();
		expect(reload).toHaveBeenCalledTimes(1);
	});
});
