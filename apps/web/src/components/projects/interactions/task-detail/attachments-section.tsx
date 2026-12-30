import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { FolderPlus, Paperclip, Upload } from "lucide-react";
import { useRef, useState } from "react";
import { useTranslation } from "react-i18next";
import { NameDialog } from "@/components/files/file-dialogs";
import { ApiErrorCode, getApiErrorCode } from "@/lib/api-error";
import {
	type AttachmentFolder,
	attachmentFoldersQueryOptions,
	createAttachmentFolder,
	deleteTaskAttachment,
	taskAttachmentsKey,
	uploadAttachment,
} from "@/lib/attachment-api";
import { notifyError } from "@/lib/notify";
import { cn } from "@/lib/utils";
import {
	AttachmentFiles,
	AttachmentFolderRow,
	type AttachmentTree,
} from "./attachment-folder";

interface AttachmentsSectionProps {
	projectId: string;
	taskId: string;
	canEdit?: boolean;
}

/** The open "New folder" dialog; without a parent the folder goes to the top. */
interface NewFolder {
	parent: AttachmentFolder | null;
}

export function AttachmentsSection({
	projectId,
	taskId,
	canEdit = true,
}: AttachmentsSectionProps) {
	const { t } = useTranslation("projects");
	const { t: tFiles } = useTranslation("files");
	const qc = useQueryClient();
	const fileInputRef = useRef<HTMLInputElement>(null);
	// Where the files of the open file picker go; null is the top.
	const pickTarget = useRef<AttachmentFolder | null>(null);
	const [isDragOver, setIsDragOver] = useState(false);
	const [newFolder, setNewFolder] = useState<NewFolder | null>(null);
	const refresh = () =>
		void qc.invalidateQueries({
			queryKey: taskAttachmentsKey(projectId, taskId),
		});

	// ── Query ──────────────────────────────────────────────────────────────
	const foldersQuery = useQuery(
		attachmentFoldersQueryOptions(projectId, taskId),
	);
	const rootId = foldersQuery.data?.root_id ?? null;
	const folders = foldersQuery.data?.folders ?? [];

	// ── Upload mutation ────────────────────────────────────────────────────
	const uploadMutation = useMutation({
		meta: { success: "added", subject: "attachment" },
		mutationFn: ({
			file,
			folder,
		}: {
			file: File;
			folder: AttachmentFolder | null;
		}) => uploadAttachment(projectId, taskId, file, { folderId: folder?.id }),
		onSettled: refresh,
		onError: (err: unknown) => {
			notifyError(
				err,
				getApiErrorCode(err) === ApiErrorCode.AttachmentInvalid
					? t("taskDetail.attachments.errors.invalid")
					: t("taskDetail.attachments.errors.uploadFailed"),
			);
		},
	});

	// ── Delete mutation ────────────────────────────────────────────────────
	const deleteMutation = useMutation({
		meta: { success: "removed", subject: "attachment" },
		mutationFn: (attachmentId: string) =>
			deleteTaskAttachment(projectId, taskId, attachmentId),
		onSettled: refresh,
		onError: (err: unknown) => {
			notifyError(
				err,
				getApiErrorCode(err) === ApiErrorCode.AttachmentNotFound
					? t("taskDetail.attachments.errors.notFound")
					: t("taskDetail.attachments.errors.deleteFailed"),
			);
		},
	});

	// ── New folder mutation ────────────────────────────────────────────────
	const folderMutation = useMutation({
		meta: { success: "created", subject: "folder" },
		mutationFn: ({ name, dialog }: { name: string; dialog: NewFolder }) =>
			createAttachmentFolder(projectId, taskId, name, dialog.parent?.id),
		// Unless the dialog was closed and opened for another folder meanwhile.
		onSuccess: (_folder, { dialog }) =>
			setNewFolder((open) => (open === dialog ? null : open)),
		onSettled: refresh,
		onError: (err: unknown) => {
			const code = getApiErrorCode(err);
			notifyError(
				err,
				code === ApiErrorCode.FileNameInvalid ||
					code === ApiErrorCode.FileNodeNotFound
					? tFiles(`errors.${code}`)
					: t("taskDetail.attachments.errors.folderFailed"),
			);
		},
	});

	const addFiles = (files: File[], folder: AttachmentFolder | null) => {
		if (!canEdit) return;
		for (const file of files) {
			uploadMutation.mutate({ file, folder });
		}
	};
	const pickFiles = (folder: AttachmentFolder | null) => {
		pickTarget.current = folder;
		fileInputRef.current?.click();
	};

	const handleFileDrop = (e: React.DragEvent) => {
		e.preventDefault();
		setIsDragOver(false);
		if (!canEdit) return;
		addFiles(Array.from(e.dataTransfer.files), null);
	};

	const handleFileInput = (e: React.ChangeEvent<HTMLInputElement>) => {
		addFiles(Array.from(e.target.files ?? []), pickTarget.current);
		if (e.target) e.target.value = "";
	};

	const tree: AttachmentTree = {
		projectId,
		taskId,
		canEdit,
		folders,
		onPickFiles: pickFiles,
		onDropFiles: addFiles,
		onNewFolder: (parent) => setNewFolder({ parent }),
		onDelete: (id) => deleteMutation.mutate(id),
	};

	return (
		<div className="space-y-3">
			<div className="flex items-center justify-between">
				<h3 className="text-xs font-semibold uppercase tracking-[0.08em] text-muted-foreground flex items-center gap-2">
					<span>{t("taskDetail.attachments.title")}</span>
					<div className="flex-1 h-px bg-linear-to-r from-border/40 to-transparent" />
				</h3>
				{canEdit && (
					<div className="flex items-center gap-1">
						<button
							type="button"
							onClick={() => setNewFolder({ parent: null })}
							// Without the folders a new one would not be shown.
							disabled={!foldersQuery.data}
							className="flex size-7 items-center justify-center rounded-lg text-muted-foreground/90 hover:text-foreground hover:bg-muted/50 transition-all duration-150 disabled:opacity-50"
							aria-label={tFiles("dialogs.newFolder.title")}
						>
							<FolderPlus className="size-3.5" />
						</button>
						<button
							type="button"
							onClick={() => pickFiles(null)}
							className="flex size-7 items-center justify-center rounded-lg text-muted-foreground/90 hover:text-foreground hover:bg-muted/50 transition-all duration-150"
							aria-label={t("taskDetail.attachments.uploadLabel")}
						>
							<Upload className="size-3.5" />
						</button>
						<input
							ref={fileInputRef}
							type="file"
							multiple
							className="sr-only"
							onChange={handleFileInput}
						/>
					</div>
				)}
			</div>

			{/* Folders first, then the files next to them. If the folders cannot
			    be loaded, every file is listed, so none is hidden. */}
			{(foldersQuery.data || foldersQuery.failureCount > 0) && (
				<div className="space-y-2 empty:hidden">
					{folders
						.filter((f) => f.parent_id === rootId)
						.map((f) => (
							<AttachmentFolderRow key={f.id} tree={tree} folder={f} />
						))}
					<AttachmentFiles tree={tree} folderId={rootId} />
				</div>
			)}

			<NameDialog
				open={!!newFolder}
				title={
					newFolder?.parent
						? t("taskDetail.attachments.newFolderIn", {
								name: newFolder.parent.name,
							})
						: tFiles("dialogs.newFolder.title")
				}
				label={tFiles("dialogs.newFolder.label")}
				initial=""
				submitLabel={tFiles("dialogs.newFolder.create")}
				pending={folderMutation.isPending}
				onSubmit={(name) =>
					newFolder && folderMutation.mutate({ name, dialog: newFolder })
				}
				onClose={() => setNewFolder(null)}
			/>

			{/* Drop zone */}
			{canEdit && (
				<button
					type="button"
					onDragOver={(e) => {
						e.preventDefault();
						setIsDragOver(true);
					}}
					onDragLeave={() => setIsDragOver(false)}
					onDrop={handleFileDrop}
					onClick={() => pickFiles(null)}
					className={cn(
						"w-full rounded-xl border-2 border-dashed p-8 text-center transition-all duration-200 cursor-pointer group/drop",
						isDragOver
							? "border-primary/50 bg-primary/5 text-primary shadow-sm shadow-primary/10"
							: "border-border/50 bg-muted/5 text-muted-foreground/90 hover:border-border/60 hover:bg-muted/10",
					)}
				>
					<div
						className={cn(
							"mx-auto mb-3 flex size-10 items-center justify-center rounded-xl transition-all duration-200",
							isDragOver
								? "bg-primary/10 text-primary"
								: "bg-muted/30 text-muted-foreground/90 group-hover/drop:bg-muted/40 group-hover/drop:text-muted-foreground",
						)}
					>
						<Paperclip className="size-5" />
					</div>
					<p className="text-sm font-medium text-muted-foreground group-hover/drop:text-muted-foreground transition-colors">
						{t("taskDetail.attachments.dropZoneTitle")}
					</p>
					<p className="text-xs mt-1.5 text-muted-foreground/90 transition-colors">
						{t("taskDetail.attachments.dropZoneSubtitle")}
					</p>
				</button>
			)}
		</div>
	);
}
