import { lazyRouteComponent } from "@tanstack/react-router";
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

	it("keeps the router from reloading a page that is being left", async () => {
		const error = new TypeError(
			"error loading dynamically imported module: /assets/routes.js",
		);
		window.dispatchEvent(new Event("beforeunload"));
		// What Vite's preload helper does: announce the failure, then reject.
		const Route = lazyRouteComponent(async () => {
			const event = new Event("vite:preloadError", { cancelable: true });
			window.dispatchEvent(Object.assign(event, { payload: error }));
			throw error;
		});
		await Route.preload?.();

		// The router's own reload would happen on this render.
		expect(() => (Route as (props: object) => unknown)({})).toThrow(error);
		expect(reload).not.toHaveBeenCalled();
	});

	it("reloads again if the page was never left after all", () => {
		window.dispatchEvent(new Event("beforeunload"));
		vi.advanceTimersByTime(11_000);
		failChunk();
		expect(reload).toHaveBeenCalledTimes(1);
	});
});
