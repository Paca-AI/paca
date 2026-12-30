import { keepPreviousData, useInfiniteQuery } from "@tanstack/react-query";
import { ChevronRight, Folder, FolderPlus, Upload } from "lucide-react";
import { lazy, Suspense, useState } from "react";
import { useTranslation } from "react-i18next";
import { LoadMoreSentinel } from "@/components/shared/load-more-sentinel";
import { Button } from "@/components/ui/button";
import {
	Collapsible,
	CollapsibleContent,
	CollapsibleTrigger,
} from "@/components/ui/collapsible";
import { Skeleton } from "@/components/ui/skeleton";
import {
	type AttachmentFolder,
	attachmentAsFileNode,
	getAttachmentDownloadURL,
	taskAttachmentsQueryOptions,
} from "@/lib/attachment-api";
import { cn } from "@/lib/utils";
import { AttachmentItem } from "./attachment-item";

// The viewer (and its heavy document libraries) is fetched only when a preview opens.
const FilePreview = lazy(() => import("@/components/files/file-preview"));

/** One task's attachments and what the section lets people do with them. */
export interface AttachmentTree {
	projectId: string;
	taskId: string;
	canEdit: boolean;
	folders: AttachmentFolder[];
	onPickFiles: (folder: AttachmentFolder) => void;
	onDropFiles: (files: File[], folder: AttachmentFolder) => void;
	onNewFolder: (parent: AttachmentFolder) => void;
	onDelete: (attachmentId: string) => void;
}

/** The files directly in one folder; every file of the task without a folder. */
export function AttachmentFiles({
	tree: { projectId, taskId, canEdit, onDelete },
	folderId,
	showLoading = false,
}: {
	tree: AttachmentTree;
	folderId: string | null;
	/** Holds the place of files that are known to be there. */
	showLoading?: boolean;
}) {
	const { t } = useTranslation("projects");
	const { t: tCommon } = useTranslation("common");
	const query = useInfiniteQuery({
		...taskAttachmentsQueryOptions(projectId, taskId, folderId),
		// The first upload gives the task its folder: keep the list meanwhile.
		placeholderData: keepPreviousData,
	});
	const attachments = query.data?.pages.flatMap((p) => p.items) ?? [];

	const [previewId, setPreviewId] = useState<string | null>(null);
	const previewFiles = attachments.map((a) =>
		attachmentAsFileNode(a, projectId),
	);
	const previewIndex = previewFiles.findIndex((f) => f.id === previewId);

	return (
		<>
			{attachments.map((att) => (
				<AttachmentItem
					key={att.id}
					attachment={att}
					projectId={projectId}
					taskId={taskId}
					canDelete={canEdit}
					onDelete={onDelete}
					onPreview={(a) => setPreviewId(a.id)}
				/>
			))}
			{query.isPending && showLoading && (
				<Skeleton className="h-16 rounded-xl" />
			)}
			{query.isError && attachments.length === 0 && (
				<p
					role="alert"
					className="flex items-center gap-2 py-1 text-xs text-muted-foreground"
				>
					{t("taskDetail.attachments.errors.loadFailed")}
					<Button
						type="button"
						variant="outline"
						size="xs"
						onClick={() => void query.refetch()}
					>
						{tCommon("common.retry")}
					</Button>
				</p>
			)}
			{attachments.length > 0 && (
				<LoadMoreSentinel
					hasMore={!!query.hasNextPage}
					isLoadingMore={query.isFetchingNextPage}
					isError={query.isFetchNextPageError}
					onLoadMore={() => void query.fetchNextPage()}
				/>
			)}
			{previewIndex >= 0 && (
				<Suspense fallback={null}>
					<FilePreview
						files={previewFiles}
						index={previewIndex}
						scope={{ projectId }}
						onIndexChange={(i) => setPreviewId(previewFiles[i]?.id ?? null)}
						onClose={() => setPreviewId(null)}
						resolveUrl={(f) =>
							getAttachmentDownloadURL(projectId, taskId, f.id)
						}
						onDownload={(f) =>
							void getAttachmentDownloadURL(projectId, taskId, f.id, {
								download: true,
							}).then((url) =>
								window.open(url, "_blank", "noopener,noreferrer"),
							)
						}
					/>
				</Suspense>
			)}
		</>
	);
}

/** A folder that opens in place. Files dropped on it are uploaded into it. */
export function AttachmentFolderRow({
	tree,
	folder,
}: {
	tree: AttachmentTree;
	folder: AttachmentFolder;
}) {
	const { t } = useTranslation("projects");
	const [open, setOpen] = useState(false);
	const [isDragOver, setIsDragOver] = useState(false);
	const subfolders = tree.folders.filter((f) => f.parent_id === folder.id);
	const isEmpty = subfolders.length === 0 && folder.file_count === 0;

	// On the whole folder, open or not; the innermost folder takes the files.
	const dropProps = tree.canEdit && {
		onDragOver: (e: React.DragEvent) => {
			if (!e.dataTransfer.types.includes("Files")) return;
			e.preventDefault();
			e.stopPropagation();
			setIsDragOver(true);
		},
		onDragLeave: () => setIsDragOver(false),
		onDrop: (e: React.DragEvent) => {
			e.preventDefault();
			e.stopPropagation();
			setIsDragOver(false);
			setOpen(true);
			tree.onDropFiles(Array.from(e.dataTransfer.files), folder);
		},
	};
	const actionClass =
		"flex size-7 shrink-0 items-center justify-center rounded-lg text-muted-foreground/90 hover:text-foreground hover:bg-muted/50 transition-all duration-150";

	return (
		<Collapsible open={open} onOpenChange={setOpen} {...dropProps}>
			<div
				className={cn(
					"group/folder flex items-center gap-3.5 rounded-xl border px-4 py-3 transition-all duration-150",
					isDragOver
						? "border-primary/50 bg-primary/5"
						: "border-border/50 bg-muted/15 hover:bg-muted/25",
				)}
			>
				<CollapsibleTrigger className="flex min-w-0 flex-1 items-center gap-3.5 text-left">
					<span className="flex size-10 shrink-0 items-center justify-center rounded-lg bg-muted/40 text-muted-foreground">
						<Folder className="size-5" />
					</span>
					<span className="min-w-0 flex-1">
						<span className="flex items-center gap-1 text-sm font-medium text-foreground">
							<span className="truncate">{folder.name}</span>
							<ChevronRight
								className={cn(
									"size-4 shrink-0 text-muted-foreground transition-transform duration-150",
									open && "rotate-90",
								)}
							/>
						</span>
						<span className="mt-0.5 block text-xs text-muted-foreground/90">
							{t("taskDetail.attachments.fileCount", {
								count: folder.file_count,
							})}
						</span>
					</span>
				</CollapsibleTrigger>
				{tree.canEdit && (
					<div className="flex items-center gap-1 opacity-0 transition-opacity duration-150 group-focus-within/folder:opacity-100 group-hover/folder:opacity-100 pointer-coarse:opacity-100">
						<button
							type="button"
							className={actionClass}
							onClick={() => {
								setOpen(true);
								tree.onNewFolder(folder);
							}}
							aria-label={t("taskDetail.attachments.newFolderIn", {
								name: folder.name,
							})}
						>
							<FolderPlus className="size-3.5" />
						</button>
						<button
							type="button"
							className={actionClass}
							onClick={() => {
								setOpen(true);
								tree.onPickFiles(folder);
							}}
							aria-label={t("taskDetail.attachments.uploadTo", {
								name: folder.name,
							})}
						>
							<Upload className="size-3.5" />
						</button>
					</div>
				)}
			</div>
			<CollapsibleContent>
				<div className="ml-2 space-y-2 border-border/50 border-l pt-2 pl-2 sm:ml-4 sm:pl-4">
					{subfolders.map((f) => (
						<AttachmentFolderRow key={f.id} tree={tree} folder={f} />
					))}
					<AttachmentFiles
						tree={tree}
						folderId={folder.id}
						showLoading={folder.file_count > 0}
					/>
					{isEmpty && (
						<p className="py-1 text-xs text-muted-foreground">
							{t("taskDetail.attachments.folderEmpty")}
						</p>
					)}
				</div>
			</CollapsibleContent>
		</Collapsible>
	);
}
