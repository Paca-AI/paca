import {
	createFullAssetOptions,
	standardRenderers,
} from "@file-viewer/preset-standard";
import { FileViewer } from "@file-viewer/react";
import { dataRenderer } from "@file-viewer/renderer-data";
import { ebookRenderer } from "@file-viewer/renderer-epub";
import { presentationRenderer } from "@file-viewer/renderer-presentation";
import { useEffect, useMemo, useRef } from "react";
import { useTranslation } from "react-i18next";
import { useIsDark } from "@/hooks/use-is-dark";
import { applyViewerTheme } from "./viewer-theme";

/** Workers, WASM and fonts, copied from node_modules by `bun run assets`. */
const assets = createFullAssetOptions("/file-viewer/");

export default function ViewerPreview({
	filename,
	buffer,
}: {
	filename: string;
	buffer: ArrayBuffer;
}) {
	const { i18n } = useTranslation();
	const isDark = useIsDark();
	const options = useMemo(
		() => ({
			...assets,
			preset: standardRenderers,
			renderers: [presentationRenderer, ebookRenderer, dataRenderer],
			theme: isDark ? ("dark" as const) : ("light" as const),
			locale: i18n.language === "en" ? "en-US" : i18n.language,
			// A book must not call out to its author's server.
			epub: { externalResources: "block" as const },
			// Download is in our own header; print and export are not offered.
			// The theme is the app's, so no switch for it either.
			toolbar: {
				download: false,
				print: false,
				exportHtml: false,
				theme: false,
			},
		}),
		[isDark, i18n.language],
	);
	const host = useRef<HTMLDivElement>(null);
	// The viewer's root exists once its own effect has run, which is before ours.
	useEffect(() => {
		if (host.current) applyViewerTheme(host.current);
	});

	return (
		<div ref={host} className="h-full">
			<FileViewer
				// The viewer keeps its own copy of a file; remount for a new one.
				key={filename}
				buffer={buffer}
				filename={filename}
				options={options}
			/>
		</div>
	);
}
