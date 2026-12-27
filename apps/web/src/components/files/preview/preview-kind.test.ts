import { DEFAULT_RENDERER_DEFINITIONS } from "@file-viewer/core";
import { standardRenderers } from "@file-viewer/preset-standard";
import { dataRenderer } from "@file-viewer/renderer-data";
import { ebookRenderer } from "@file-viewer/renderer-epub";
import { presentationRenderer } from "@file-viewer/renderer-presentation";
import { describe, expect, it } from "vitest";
import { previewTarget } from "./preview-kind";

/** Every extension the previous viewer previewed, bar 3D models; none may be lost. */
const SUPPORTED = `
jpg jpeg png gif webp svg bmp ico heic heif avif tif tiff psd cr2 nef arw dng raf orf jp2 jpx j2k
pdf doc docx xls xlsx csv tsv ppt pptx msg epub mobi azw azw3 kf8 zip xml json jsonc md markdown
srt vtt lrc elrc ass ssa ttml dfxp ttf otf woff woff2 dxf
mp4 webm ogv mov avi mkv m4v 3gp flv mp3 wav ogg m4a flac aac
txt log lock js jsx ts tsx cjs mjs cts mts py java cpp c h cs php rb go mod rs swift kt scala lua vim
html vue svelte astro css scss sass less dart graphql gql proto prisma yaml yml toml ini conf env
properties tf tfvars diff patch sh bash zsh ps1 bat cmd sql tex map
`
	.trim()
	.split(/\s+/);

const VIEWER_EXTENSIONS = new Set(
	DEFAULT_RENDERER_DEFINITIONS.flatMap((definition) => definition.extensions),
);

/** The renderers viewer-preview.tsx passes to file-viewer. */
const SHIPPED = new Set(
	[
		...standardRenderers.renderers,
		presentationRenderer,
		ebookRenderer,
		dataRenderer,
	].flatMap((plugin) => [
		...(plugin.definitions ?? []).map((definition) => definition.id),
		...(plugin.handlers ?? []).map((handler) => handler.rendererId),
	]),
);
const NOT_SHIPPED = DEFAULT_RENDERER_DEFINITIONS.filter(
	(definition) => !SHIPPED.has(definition.id),
).flatMap((definition) => definition.extensions);

const extension = (name: string) => name.slice(name.lastIndexOf(".") + 1);

describe("previewTarget", () => {
	it.each(SUPPORTED)("has a way to preview .%s", (ext) => {
		const { kind, filename } = previewTarget(`file.${ext}`);
		if (kind === "viewer") {
			expect(VIEWER_EXTENSIONS).toContain(extension(filename));
		}
	});

	it.each(NOT_SHIPPED)("does not ask for a renderer to show .%s", (ext) => {
		const { kind, filename } = previewTarget(`file.${ext}`);
		if (kind === "viewer") expect(extension(filename)).toBe("txt");
	});

	it("never sends a CAD drawing to the AGPL engine", () => {
		expect(previewTarget("plan.DXF").kind).toBe("dxf");
	});

	it("names a file without an extension after its content type", () => {
		expect(previewTarget("pasted", "image/png").filename).toBe("pasted.png");
		expect(previewTarget("Dockerfile").filename).toBe("Dockerfile.txt");
	});

	it("tells TypeScript from a video transport stream", () => {
		expect(previewTarget("a.ts", "text/plain").kind).toBe("viewer");
		expect(previewTarget("a.ts", "video/mp2t").kind).toBe("video");
	});

	it("plays media known only by its content type", () => {
		expect(previewTarget("clip", "video/mp4").kind).toBe("video");
		expect(previewTarget("song", "audio/mpeg").kind).toBe("audio");
	});
});
