// Runs before first paint. A file rather than an inline <script> so that the
// gateway's Content-Security-Policy can refuse inline script.

// Apply the stored theme.
(() => {
	try {
		const stored = window.localStorage.getItem("theme");
		const mode =
			stored === "light" || stored === "dark" || stored === "auto"
				? stored
				: "auto";
		const prefersDark = window.matchMedia(
			"(prefers-color-scheme: dark)",
		).matches;
		const resolved = mode === "auto" ? (prefersDark ? "dark" : "light") : mode;
		const root = document.documentElement;
		root.classList.remove("light", "dark");
		root.classList.add(resolved);
		if (mode === "auto") {
			root.removeAttribute("data-theme");
		} else {
			root.setAttribute("data-theme", mode);
		}
		root.style.colorScheme = resolved;
	} catch (_e) {}
})();

// Set `lang` before first paint so locale-specific font rules (e.g. Vietnamese)
// apply immediately, avoiding a flash of the wrong font. Keep the list in sync
// with SUPPORTED_LANGUAGES in src/i18n/config.ts.
(() => {
	try {
		const supported = [
			"en",
			"vi",
			"ko",
			"zh-CN",
			"zh-TW",
			"ja",
			"es",
			"fr",
			"ru",
			"pt-BR",
			"ka",
			"hu",
			"uk",
		];
		const stored = window.localStorage.getItem("locale");
		let locale = supported.includes(stored) ? stored : null;
		if (!locale) {
			const nav = navigator.language || "";
			const base = nav.split("-")[0];
			locale = supported.includes(nav)
				? nav
				: supported.includes(base)
					? base
					: null;
		}
		document.documentElement.lang = locale || "en";
	} catch (_e) {}
})();
