/**
 * Decides how a file is previewed. Most types go to file-viewer as they are;
 * this covers the ones it does not handle, or does not recognise by name.
 */
export type PreviewKind =
	| "viewer"
	| "video"
	| "audio"
	| "raw"
	| "jp2"
	| "dxf"
	| "mobi"
	| "none";

const KINDS: Partial<Record<PreviewKind, string[]>> = {
	video: [
		"mp4",
		"webm",
		"ogv",
		"mov",
		"avi",
		"mkv",
		"m4v",
		"3gp",
		"flv",
		"m2ts",
	],
	audio: ["mp3", "wav", "ogg", "oga", "opus", "m4a", "flac", "aac", "weba"],
	raw: ["cr2", "nef", "arw", "dng", "raf", "orf"],
	jp2: ["jp2", "jpx", "j2k"],
	dxf: ["dxf"],
	mobi: ["mobi", "azw", "azw3", "kf8"],
	// Types no shipped renderer reads, 3D models among them; CAD is left out for its licence.
	none: (
		"dwg dwf dwfx xps rtf pages numbers key wpd wp wp5 wp6 hwp hwpx chm olb dra gds oas oasis " +
		"stl obj gltf glb ply fbx 3ds 3mf amf usd usda usdc usdz kmz step stp iges igs ifc 3dm brep pcd wrl vrml " +
		"xyz vtk vtp shp xmind dcm dicom p7m p7s p7c p7b pkcs7 cms cmsc tsd tst tsq tsr asics scs " +
		"asice sce ers sig pgp gpg jws psb pdd psdt ait idml icml idms inx fla xfl xd indd indt ps " +
		"ase aco abr csh pat grd asl bin hex elf exe dll class macho"
	).split(" "),
};

// Plain-text types file-viewer does not list; it shows them once named .txt.
const EXTRA_TEXT = new Set(
	"srt vtt elrc ass ssa ttml dfxp typ typst geojson kml gpx excalidraw drawio dio mermaid mmd plantuml puml bpmn gbr ger gerber gtl gbl gts gbs gto gbo gtp gbp gm1 gml gko gta gba gdl gdd drl xln exc ncd xnc excellon gcode nc ngc tap cnc gco ncl asc dae lock mod scala lua vim scss sass less svelte astro dart graphql gql prisma conf env properties tf tfvars zsh ps1 bat cmd map".split(
		" ",
	),
);

// For names without an extension, such as a pasted image.
const EXTENSION_BY_MIME: Record<string, string> = {
	"application/pdf": "pdf",
	"application/json": "json",
	"application/xml": "xml",
	"application/zip": "zip",
	"application/epub+zip": "epub",
	"application/vnd.ms-outlook": "msg",
	"application/msword": "doc",
	"application/vnd.ms-excel": "xls",
	"application/vnd.ms-powerpoint": "ppt",
	"application/vnd.openxmlformats-officedocument.wordprocessingml.document":
		"docx",
	"application/vnd.openxmlformats-officedocument.spreadsheetml.sheet": "xlsx",
	"application/vnd.openxmlformats-officedocument.presentationml.presentation":
		"pptx",
	"image/jpeg": "jpg",
	"image/png": "png",
	"image/gif": "gif",
	"image/webp": "webp",
	"image/svg+xml": "svg",
	"image/bmp": "bmp",
	"image/tiff": "tiff",
	"image/avif": "avif",
	"image/heic": "heic",
	"text/markdown": "md",
	"text/csv": "csv",
	"text/html": "html",
	"text/xml": "xml",
};

function extensionOf(name: string): string {
	const base = name.split(/[\\/]/).pop() ?? "";
	const dot = base.lastIndexOf(".");
	return dot === -1 ? "" : base.slice(dot + 1).toLowerCase();
}

export function previewTarget(
	name: string,
	contentType = "",
): { kind: PreviewKind; filename: string } {
	const ext = extensionOf(name);
	const mime = contentType.split(";")[0].trim().toLowerCase();

	for (const [kind, extensions] of Object.entries(KINDS)) {
		if (extensions.includes(ext)) {
			return { kind: kind as PreviewKind, filename: name };
		}
	}
	// .ts is TypeScript unless the upload says it is an MPEG transport stream.
	if (ext === "ts" && mime !== "video/mp2t") {
		return { kind: "viewer", filename: name };
	}
	if (mime.startsWith("video/")) return { kind: "video", filename: name };
	if (mime.startsWith("audio/")) return { kind: "audio", filename: name };
	if (ext === "cts" || ext === "mts") {
		return { kind: "viewer", filename: `${name}.ts` };
	}
	if (EXTRA_TEXT.has(ext)) return { kind: "viewer", filename: `${name}.txt` };
	if (!ext) {
		const known = EXTENSION_BY_MIME[mime];
		// Dockerfile, Makefile, LICENSE and the like are text.
		return { kind: "viewer", filename: `${name}.${known ?? "txt"}` };
	}
	return { kind: "viewer", filename: name };
}
