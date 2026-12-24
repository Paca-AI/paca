import { useQuery } from "@tanstack/react-query";
import { lazy, Suspense } from "react";
import { useTranslation } from "react-i18next";
import type { FileNode } from "@/lib/files-api";
import { fromDxf, fromJp2, fromRaw } from "./convert";
import { previewTarget } from "./preview-kind";
import { PreviewStatus } from "./preview-status";

const ViewerPreview = lazy(() => import("./viewer-preview"));
const MobiPreview = lazy(() => import("./mobi-preview"));

async function load(url: string, name: string, type: string) {
	const response = await fetch(url);
	if (!response.ok) throw new Error(`Request failed: ${response.status}`);
	const buffer = await response.arrayBuffer();
	const { kind, filename } = previewTarget(name, type);
	if (kind === "raw") return fromRaw(buffer, filename);
	if (kind === "jp2") return fromJp2(buffer, filename);
	if (kind === "dxf") return fromDxf(buffer, filename);
	return { buffer, filename };
}

/** The content of one previewed file. */
export default function PreviewBody({
	node,
	url,
}: {
	node: FileNode;
	url: string;
}) {
	const type = node.content_type || "";
	const { kind } = previewTarget(node.name, type);
	// The browser plays media straight from the URL, without loading it first.
	const media = kind === "video" || kind === "audio";
	const { t } = useTranslation("files");

	const file = useQuery({
		queryKey: ["files", "preview-content", node.id],
		queryFn: () => load(url, node.name, type),
		enabled: !media && kind !== "none",
		retry: false,
		staleTime: Number.POSITIVE_INFINITY,
		// File bytes are not kept once the preview closes.
		gcTime: 0,
	});

	if (kind === "none") {
		return (
			<p className="flex h-full items-center justify-center text-center text-sm">
				{t("preview.unsupported")}
			</p>
		);
	}
	if (kind === "video") {
		return (
			// biome-ignore lint/a11y/useMediaCaption: an upload has no caption track
			<video src={url} controls className="h-full w-full" />
		);
	}
	if (kind === "audio") {
		return (
			<div className="flex h-full items-center justify-center">
				{/* biome-ignore lint/a11y/useMediaCaption: no caption track */}
				<audio src={url} controls className="w-full max-w-xl" />
			</div>
		);
	}
	if (!file.data) return <PreviewStatus failed={file.isError} />;

	const { buffer, filename } = file.data;
	return (
		<Suspense fallback={<PreviewStatus />}>
			{kind === "mobi" ? (
				<MobiPreview name={node.name} buffer={buffer} />
			) : (
				<ViewerPreview filename={filename} buffer={buffer} />
			)}
		</Suspense>
	);
}
