import { describe, expect, it } from "vitest";
import { applyViewerTheme } from "./viewer-theme";

describe("applyViewerTheme", () => {
	it("themes each viewer root once", () => {
		const host = document.createElement("div");
		const viewer = host.appendChild(document.createElement("div"));
		const root = viewer.attachShadow({ mode: "open" });

		applyViewerTheme(host);
		applyViewerTheme(host);

		const sheets = root.querySelectorAll("style[data-paca-theme]");
		expect(sheets).toHaveLength(1);
		expect(sheets[0].textContent).toContain(
			"--file-viewer-toolbar-bg: var(--background)",
		);
	});
});
