const RELOAD_KEY = "paca:preload-error-reload-at";
const RELOAD_COOLDOWN_MS = 60_000;
// How long after starting to leave the page still counts as leaving. The leave can
// be called off (an unsaved-changes prompt), so it cannot count forever.
const LEAVING_MS = 10_000;

// lazyRouteComponent skips its reload when it finds the failed chunk's mark here.
// The event fires before the failed import rejects, so the mark is in place.
function stopRouterReload(error: Error | undefined): void {
	try {
		sessionStorage.setItem(`tanstack_router_reload:${error?.message}`, "1");
	} catch {
		// No sessionStorage: the router cannot reload either.
	}
}

/**
 * A lazy chunk or its stylesheet that fails to load (a transient network error,
 * or a tab still holding the previous deploy's chunk names) would leave the page
 * on "Something went wrong" until the user retries. Reload once to fetch the
 * current ones; not again within a minute, so a chunk that keeps failing shows
 * the error instead of reloading in a loop.
 *
 * Not while the page is being left: Safari and Firefox cancel its pending chunks
 * then, and reloading would replace the navigation that cancelled them.
 *
 * This is the only reload: TanStack Router's lazy routes reload on a failed
 * chunk too, knowing nothing of the above.
 */
export function installPreloadErrorReload(): void {
	let leftAt = Number.NEGATIVE_INFINITY;
	const leaving = () => {
		leftAt = Date.now();
	};
	// "beforeunload" comes first, but iOS Safari does not fire it; "pagehide"
	// covers it, and a navigation slow enough to outlast LEAVING_MS.
	window.addEventListener("beforeunload", leaving);
	window.addEventListener("pagehide", leaving);
	window.addEventListener("vite:preloadError", (event) => {
		stopRouterReload(event.payload);
		if (Date.now() - leftAt < LEAVING_MS) return;
		try {
			const last = Number(sessionStorage.getItem(RELOAD_KEY) ?? 0);
			if (Date.now() - last < RELOAD_COOLDOWN_MS) return;
			sessionStorage.setItem(RELOAD_KEY, String(Date.now()));
		} catch {
			// No sessionStorage: no way to tell a first failure from a loop.
			return;
		}
		event.preventDefault();
		window.location.reload();
	});
}
