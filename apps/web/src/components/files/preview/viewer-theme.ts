/**
 * file-viewer draws in a shadow root with a palette of its own and no option to
 * change it. The app's color tokens are inherited into that root, so this sheet
 * only has to point the viewer at them; it then follows light and dark as well.
 */
// Repeated so it outranks the viewer's own `[data-viewer-theme="dark"]` rules.
const SHELL = ".file-viewer-web-shell".repeat(3);

const THEME = `
${SHELL} {
	--file-viewer-bg: var(--background);
	--file-viewer-content-bg: var(--muted);
	--file-viewer-render-surface-background: var(--muted);
	--file-viewer-text: var(--foreground);
	--file-viewer-muted: var(--muted-foreground);
	--file-viewer-border: var(--sidebar-border);
	--file-viewer-toolbar-bg: var(--background);
	--file-viewer-toolbar-border: var(--sidebar-border);
	--file-viewer-toolbar-shadow: none;
	--file-viewer-panel: var(--card);
	--file-viewer-group-bg: var(--muted);
	--file-viewer-group-border: var(--sidebar-border);
	--file-viewer-button-color: var(--foreground);
	--file-viewer-button-disabled-color: var(--muted-foreground);
	--file-viewer-button-hover-bg: var(--accent);
	--file-viewer-button-hover-color: var(--foreground);
	--file-viewer-input-bg: var(--background);
	--file-viewer-input-color: var(--foreground);
	--file-viewer-focus-ring: var(--ring);
	--file-viewer-font: 14px/1.45 var(--font-sans);
}
${SHELL} .markdown-viewer,
${SHELL} .code-viewer {
	background: var(--muted);
}
${SHELL} .markdown-viewer .markdown-body {
	background: var(--card);
	color: var(--card-foreground);
}
${SHELL} .markdown-body a {
	color: var(--primary);
}
${SHELL} .markdown-body {
	--bgColor-default: var(--card);
	--bgColor-muted: var(--muted);
	--borderColor-default: var(--border);
	--borderColor-muted: var(--border);
	--fgColor-default: var(--card-foreground);
	--fgColor-accent: var(--primary);
}
/* The grid is painted on a canvas, which reads these. */
${SHELL} .excel-wrapper {
	background: var(--background);
	color: var(--foreground);
	--evt-color-primary: var(--primary);
	--evt-body-bg-color: var(--card);
	--evt-body-text-color: var(--card-foreground);
	--evt-header-bg-color: var(--muted);
	--evt-header-text-color: var(--muted-foreground);
	--evt-footer-bg-color: var(--muted);
	--evt-footer-text-color: var(--foreground);
	--evt-border-color: var(--border);
	--evt-stripe-color: var(--muted);
	--evt-scroller-track-color: var(--muted);
	--evt-scroller-color: var(--border);
	--evt-select-border-color: var(--primary);
}
${SHELL} .excel-wrapper .table-wrapper,
${SHELL} .excel-wrapper .toolbar {
	background: var(--background);
	border-color: var(--sidebar-border);
}
${SHELL} .excel-wrapper .sheet-tab,
${SHELL} .excel-wrapper .summary {
	color: var(--muted-foreground);
}
${SHELL} .excel-wrapper .sheet-tab.active {
	background: var(--accent);
	border-color: var(--primary);
	color: var(--foreground);
}
${SHELL} .pdf-shell,
${SHELL} .pdf-wrapper {
	background: var(--muted);
}
${SHELL} .pdf-toolbar,
${SHELL} .pdf-nav-pane,
${SHELL} .pdf-nav-head {
	background: var(--background);
	border-color: var(--sidebar-border);
	color: var(--foreground);
}
${SHELL} .pdf-nav-head,
${SHELL} .pdf-nav-head * {
	border-color: var(--sidebar-border);
	color: var(--foreground);
}
${SHELL} .pdf-toolbar-group,
${SHELL} .pdf-nav-tabs,
${SHELL} .pdf-icon-button,
${SHELL} .pdf-scale-button,
${SHELL} .pdf-page-meter,
${SHELL} .pdf-rotation-meter,
${SHELL} .pdf-page-button,
${SHELL} .pdf-outline-button,
${SHELL} .pdf-nav-tabs button {
	background: transparent;
	border-color: var(--sidebar-border);
	color: var(--foreground);
}
${SHELL} .pdf-page-button--active,
${SHELL} .pdf-icon-button--active,
${SHELL} .pdf-nav-tabs button[aria-selected="true"],
${SHELL} .pdf-nav-tabs button.active {
	background: var(--accent);
	border-color: var(--primary);
	color: var(--foreground);
	box-shadow: none;
}
${SHELL} .pdf-page-button > * {
	color: inherit;
}
`;

/** Themes every viewer root under `host`; each gets the sheet once. */
export function applyViewerTheme(host: HTMLElement) {
	for (const element of host.querySelectorAll("*")) {
		const root = element.shadowRoot;
		if (!root || root.querySelector("style[data-paca-theme]")) continue;
		const style = document.createElement("style");
		style.dataset.pacaTheme = "";
		style.textContent = THEME;
		root.append(style);
	}
}
