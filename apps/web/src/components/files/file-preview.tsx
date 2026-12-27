import { useQuery } from "@tanstack/react-query";
import { ChevronLeft, ChevronRight, Download, X } from "lucide-react";
import { useEffect } from "react";
import { createPortal } from "react-dom";
import { useTranslation } from "react-i18next";
import { Button } from "@/components/ui/button";
import {
	type FileNode,
	type FileScope,
	formatFileSize,
	getNodeDownload,
	MAX_PREVIEW_BYTES,
	scopeOfNode,
} from "@/lib/files-api";
import PreviewBody from "./preview/preview-body";
import { PreviewStatus } from "./preview/preview-status";

/**
 * Full-screen preview of one file of a list, with previous/next across the
 * list. The viewers are loaded only when a preview opens (this module is
 * imported lazily). The presigned URL is fetched for the file being shown
 * only, not for the whole folder.
 */
export default function FilePreview({
	files,
	index,
	scope,
	onIndexChange,
	onClose,
	onDownload,
	resolveUrl,
}: {
	files: FileNode[];
	index: number;
	scope: FileScope;
	onIndexChange: (i: number) => void;
	onClose: () => void;
	onDownload: (n: FileNode) => void;
	/**
	 * Fetches the URL to show for a file. Defaults to the file manager's own
	 * download URL; other surfaces (task attachments) pass their own so access
	 * is judged by the API they already use.
	 */
	resolveUrl?: (n: FileNode) => Promise<string>;
}) {
	const { t } = useTranslation("files");
	const node = files[index];
	const tooLarge = !!node && node.size > MAX_PREVIEW_BYTES;
	const nodeScope = node
		? node.project_id
			? scopeOfNode(node)
			: scope
		: scope;

	const download = useQuery({
		queryKey: [
			"files",
			"preview-url",
			resolveUrl ? "custom" : "node",
			node?.id,
		],
		queryFn: async () =>
			resolveUrl
				? { url: await resolveUrl(node) }
				: getNodeDownload(nodeScope, node.id),
		enabled: !!node && !tooLarge,
		// Presigned URLs live 15 minutes; refetch before reusing an old one.
		staleTime: 10 * 60_000,
		gcTime: 10 * 60_000,
	});

	const hasPrev = index > 0;
	const hasNext = index < files.length - 1;
	useEffect(() => {
		const onKey = (e: KeyboardEvent) => {
			if (e.key === "Escape") onClose();
			if (e.key === "ArrowLeft" && hasPrev) onIndexChange(index - 1);
			if (e.key === "ArrowRight" && hasNext) onIndexChange(index + 1);
		};
		window.addEventListener("keydown", onKey);
		return () => window.removeEventListener("keydown", onKey);
	}, [hasPrev, hasNext, index, onIndexChange, onClose]);

	if (!node) return null;

	return createPortal(
		<div
			role="dialog"
			aria-modal="true"
			aria-label={node.name}
			className="pointer-events-auto fixed inset-0 z-[100] flex flex-col bg-background text-foreground"
		>
			<header className="flex items-center gap-2 border-sidebar-border border-b px-4 py-2">
				<h2 className="min-w-0 flex-1 truncate font-medium text-sm">
					{node.name}
				</h2>
				<span className="text-muted-foreground text-xs tabular-nums">
					{index + 1}/{files.length}
				</span>
				<Button
					variant="ghost"
					size="icon"
					aria-label={t("preview.download")}
					onClick={() => onDownload(node)}
				>
					<Download className="size-5" />
				</Button>
				<Button
					variant="ghost"
					size="icon"
					aria-label={t("preview.close")}
					onClick={onClose}
				>
					<X className="size-5" />
				</Button>
			</header>
			<div className="min-h-0 flex-1 bg-muted">
				{tooLarge ? (
					<div className="flex h-full flex-col items-center justify-center gap-4">
						<p className="max-w-md text-center text-sm">
							{t("preview.tooLarge", { size: formatFileSize(node.size) })}
						</p>
						<Button onClick={() => onDownload(node)}>
							<Download className="size-4" />
							{t("preview.download")}
						</Button>
					</div>
				) : download.data ? (
					<PreviewBody key={node.id} node={node} url={download.data.url} />
				) : (
					<PreviewStatus failed={download.isError} />
				)}
			</div>
			{hasPrev && (
				<Button
					variant="outline"
					size="icon-lg"
					className="fixed top-1/2 left-4 -translate-y-1/2 rounded-full bg-background shadow-md"
					aria-label={t("preview.previous")}
					onClick={() => onIndexChange(index - 1)}
				>
					<ChevronLeft className="size-5" />
				</Button>
			)}
			{hasNext && (
				<Button
					variant="outline"
					size="icon-lg"
					className="fixed top-1/2 right-4 -translate-y-1/2 rounded-full bg-background shadow-md"
					aria-label={t("preview.next")}
					onClick={() => onIndexChange(index + 1)}
				>
					<ChevronRight className="size-5" />
				</Button>
			)}
		</div>,
		document.body,
	);
}
