// Regression tests for preserving board scroll position when opening and
// closing task detail modals in interaction-layout.tsx (issue #642).

import {
	createBrowserHistory,
	createRootRoute,
	createRoute,
	createRouter,
	RouterProvider,
} from "@tanstack/react-router";
import { act, fireEvent, render, waitFor } from "@testing-library/react";
import { afterEach, describe, expect, it, vi } from "vitest";
import { syncTaskIdSearchParam } from "./view-utils";

describe("syncTaskIdSearchParam (scroll position preservation)", () => {
	afterEach(() => {
		window.sessionStorage.clear();
		window.history.replaceState(null, "", "/");
	});

	it("preserves board horizontal and vertical scroll position across modal open and close with router scrollRestoration enabled", async () => {
		window.sessionStorage.clear();
		window.history.replaceState(
			null,
			"",
			"/projects/p1/interactions/sprints/s1",
		);

		const scrollToSpy = vi
			.spyOn(window, "scrollTo")
			.mockImplementation(() => {});

		const rootRoute = createRootRoute();
		const otherRoute = createRoute({
			getParentRoute: () => rootRoute,
			path: "/home",
			component: () => <div>Home</div>,
		});
		const boardRoute = createRoute({
			getParentRoute: () => rootRoute,
			path: "/projects/$projectId/interactions/sprints/$sprintId",
			component: () => (
				<div className="flex flex-1 overflow-x-auto" data-testid="board-scroll">
					<div>Col 1</div>
					<div>Col 10</div>
				</div>
			),
		});
		const routeTree = rootRoute.addChildren([boardRoute, otherRoute]);
		const history = createBrowserHistory();
		const router = createRouter({
			routeTree,
			history,
			scrollRestoration: true,
		});

		try {
			const { getByTestId } = render(<RouterProvider router={router} />);
			await waitFor(() => expect(getByTestId("board-scroll")).toBeTruthy());

			// 1. Earlier in the session: open & close a task at top-left (0, 0),
			//    then leave and revisit the board. Previously, pushState({}, ...)
			//    stripped __TSR_key so scrollRestoration cached (0, 0) under the
			//    bare board href and snapped back to (0, 0) on every future close.
			act(() => {
				syncTaskIdSearchParam("task-early", router.history);
				syncTaskIdSearchParam(null, router.history);
			});
			const board1 = getByTestId("board-scroll");
			board1.scrollLeft = 0;
			board1.scrollTop = 0;
			fireEvent.scroll(board1);

			await act(async () => {
				await router.navigate({ to: "/home" });
			});
			await act(async () => {
				await router.navigate({
					to: "/projects/$projectId/interactions/sprints/$sprintId",
					params: { projectId: "p1", sprintId: "s1" },
				});
			});
			await waitFor(() => expect(getByTestId("board-scroll")).toBeTruthy());

			// 2. Scroll the board far to the right (e.g. column 10).
			const board2 = getByTestId("board-scroll");
			board2.scrollLeft = 1800;
			board2.scrollTop = 240;
			fireEvent.scroll(board2);

			const keyBeforeOpen = (window.history.state as { __TSR_key?: string })
				?.__TSR_key;
			expect(keyBeforeOpen).toBeTruthy();

			const onRenderedSpy = vi.fn();
			const unsubRendered = router.subscribe("onRendered", onRenderedSpy);
			scrollToSpy.mockClear();

			// 3. Open task in column 10 and then close it by clicking "X".
			act(() => {
				syncTaskIdSearchParam("task-col-10", router.history);
			});
			expect(new URL(window.location.href).searchParams.get("taskId")).toBe(
				"task-col-10",
			);

			act(() => {
				syncTaskIdSearchParam(null, router.history);
			});
			expect(
				new URL(window.location.href).searchParams.get("taskId"),
			).toBeNull();

			// Let any microtasks settle to confirm no async router load/scroll runs.
			await act(async () => {
				await new Promise((r) => setTimeout(r, 20));
			});

			unsubRendered();

			expect(board2.scrollLeft).toBe(1800);
			expect(board2.scrollTop).toBe(240);
			expect((window.history.state as { __TSR_key?: string })?.__TSR_key).toBe(
				keyBeforeOpen,
			);
			expect(onRenderedSpy).not.toHaveBeenCalled();
			expect(scrollToSpy).not.toHaveBeenCalled();
		} finally {
			history.destroy();
			scrollToSpy.mockRestore();
		}
	});

	it("preserves existing search params while setting and clearing taskId", () => {
		window.history.replaceState(
			{ __TSR_key: "keep-me", __TSR_index: 2 },
			"",
			"/projects/p1/interactions/sprints/s1?foo=bar",
		);

		syncTaskIdSearchParam("task-42");
		expect(window.location.search).toBe("?foo=bar&taskId=task-42");
		expect(window.history.state).toEqual({
			__TSR_key: "keep-me",
			__TSR_index: 2,
		});

		syncTaskIdSearchParam(null);
		expect(window.location.search).toBe("?foo=bar");
		expect(window.history.state).toEqual({
			__TSR_key: "keep-me",
			__TSR_index: 2,
		});
	});
});
