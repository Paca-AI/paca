import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import {
	type ShouldBlockFn,
	useBlocker,
	useNavigate,
} from "@tanstack/react-router";
import {
	AlertCircle,
	Check,
	Download,
	Link2,
	MessageSquare,
	UserPlus,
} from "lucide-react";
import {
	type RefObject,
	useCallback,
	useEffect,
	useImperativeHandle,
	useRef,
	useState,
} from "react";
import { createPortal } from "react-dom";
import { useTranslation } from "react-i18next";
import { ReportIssueButton } from "@/components/report-issue-button";
import { NoPermissionState } from "@/components/shared/no-permission-state";
import {
	PathBreadcrumb,
	type PathCrumb,
} from "@/components/shared/path-breadcrumb";
import {
	AlertDialog,
	AlertDialogAction,
	AlertDialogCancel,
	AlertDialogContent,
	AlertDialogDescription,
	AlertDialogFooter,
	AlertDialogHeader,
	AlertDialogTitle,
} from "@/components/ui/alert-dialog";
import { Button } from "@/components/ui/button";
import { Skeleton } from "@/components/ui/skeleton";
import { toast } from "@/components/ui/toast";
import { useProjectPermissions } from "@/hooks/use-project-permissions";
import { getHttpStatus, isForbiddenError } from "@/lib/api-error";
import { copyToClipboard } from "@/lib/clipboard";
import {
	type Document,
	docFolderPathQueryOptions,
	docQueryKeys,
	docQueryOptions,
	docUrl,
	downloadDocMarkdown,
	getDocument,
	updateDocument,
} from "@/lib/doc-api";
import { fileNodePathQueryOptions } from "@/lib/files-api";
import { notifyError } from "@/lib/notify";
import { projectQueryOptions } from "@/lib/project-api";
import { useCurrentContextStore } from "@/lib/shortcuts/current-context-store";
import { cn } from "@/lib/utils";
import { AskToCompleteDialog } from "./ask-to-complete-dialog";
import { DocActivityPane } from "./doc-activity-pane";
import { DocEditor, type DocEditorHandle } from "./doc-editor";
import { isDocLockedError, markDocLocked } from "./doc-lock";
import { createDocSaver, DocConflictError } from "./doc-save";
import { ManagedCopyBanner } from "./managed-copy-banner";

type RightPanel = "activity" | null;

type Saver = ReturnType<typeof createDocSaver>;

/** Runs `leave` now, or once the person agreed to discard unsaved text. */
export type LeaveDocument = (leave: () => void) => void;

const leavesPage: ShouldBlockFn = ({ current, next }) =>
	current.pathname !== next.pathname;

interface DocumentPaneProps {
	projectId: string;
	docId: string;
	/** Embeds the pane in a host that has its own header (the note view's tab
	 *  bar): the pane draws no header bar, and its save status and comments
	 *  and activity toggle are rendered into this element instead (nothing
	 *  until it is non-null). Leave undefined for the pane's own header. */
	headerSlot?: HTMLElement | null;
	/** For a host that can close the pane without a navigation, which the pane
	 *  cannot see coming: it must close it through this. */
	leaveRef?: RefObject<LeaveDocument | null>;
}

/**
 * One document: its breadcrumb and actions, the managed-copy banner, the
 * BlockNote editor and the comments and activity pane. It opens for reading.
 * Edit joins the live editing session, and nothing is saved until the person
 * chooses Update; an empty document opens for editing. The docs route shows it
 * for a document of the docs tree, and a note view for its one document.
 */
export function DocumentPane({
	projectId,
	docId,
	headerSlot,
	leaveRef,
}: DocumentPaneProps) {
	const { t } = useTranslation("projects");
	const navigate = useNavigate();
	const { hasProjectPermission } = useProjectPermissions(projectId);
	const canWrite = hasProjectPermission("docs:write");
	const qc = useQueryClient();

	const {
		data: doc,
		isError,
		error: docError,
	} = useQuery(docQueryOptions(projectId, docId));

	// Register this doc as "currently on screen" for the chat composer's
	// quick-add affordance — see lib/shortcuts/current-context-store.ts.
	useEffect(() => {
		if (!doc) return;
		useCurrentContextStore.getState().setActive({
			type: "doc",
			id: docId,
			projectId,
			title: doc.title,
		});
		return () => {
			useCurrentContextStore.getState().clearActive("doc", docId);
		};
	}, [doc, docId, projectId]);

	const [rightPanel, setRightPanel] = useState<RightPanel>(null);
	const [dirty, setDirtyState] = useState(false);
	// Mirrors `dirty` synchronously, for the lock effect below.
	const dirtyRef = useRef(false);
	const setDirty = useCallback((value: boolean) => {
		dirtyRef.current = value;
		setDirtyState(value);
	}, []);
	// Counts edits, so a save that finishes can tell whether the person typed
	// since it was sent (then the text is still not saved).
	const editsRef = useRef(0);
	const editorRef = useRef<DocEditorHandle>(null);
	const docIdRef = useRef(docId);
	docIdRef.current = docId;

	// A locked managed copy is read-only here: it is edited in its repository.
	const locked = !!doc?.source_locked;
	const editable = canWrite && !locked;

	// The document being edited, if any. By id, as the page is reused for other
	// docs, which open for reading. It lasts until the person ends it, or a lock
	// does: losing access or a failed refetch must not take unsaved text away.
	const [session, setSession] = useState<{
		docId: string;
		saver: Saver;
		/** Whether the person asked to edit, so the caret goes to the text. */
		asked: boolean;
	} | null>(null);
	const editing = session?.docId === docId;
	const unsaved = editing && dirty;

	// Said once per lock: the realtime event and a refused save can both
	// report the same lost edit.
	const notSavedShownRef = useRef(false);
	const showEditNotSaved = useCallback(() => {
		if (notSavedShownRef.current) return;
		notSavedShownRef.current = true;
		toast.add({
			type: "error",
			title: t("docs.managedCopy.locked"),
			description: t("docs.managedCopy.editNotSaved"),
		});
	}, [t]);

	// The document was locked while open (by someone else, or by a push): the
	// editor turns read-only and drops what was not saved yet; say so.
	const wasLockedRef = useRef(locked);
	// The page is reused for another doc: start its lock tracking afresh.
	const trackedDocRef = useRef(docId);
	useEffect(() => {
		if (trackedDocRef.current === docId) return;
		trackedDocRef.current = docId;
		notSavedShownRef.current = false;
		wasLockedRef.current = false;
	}, [docId]);
	useEffect(() => {
		if (locked && !wasLockedRef.current && dirtyRef.current) {
			showEditNotSaved();
		}
		if (locked) {
			setDirty(false);
			setSession(null);
		} else notSavedShownRef.current = false;
		wasLockedRef.current = locked;
	}, [locked, setDirty, showEditNotSaved]);

	const invalidateDocLists = useCallback(
		(folderId: string | null | undefined) => {
			qc.invalidateQueries({ queryKey: docQueryKeys.list(projectId) });
			if (folderId) {
				qc.invalidateQueries({
					queryKey: docQueryKeys.list(projectId, folderId),
				});
			}
		},
		[qc, projectId],
	);

	// Content saves go through If-Match (see doc-save.ts). The saver starts
	// from the document as it was when editing began, not from a refetch: an
	// open editor ignores a refetch, so its hash would claim content the editor
	// never took in. Each save carries its own saver (the pane is reused for
	// other docs), and the editor is only consulted while it shows that doc.
	const makeSaver = useCallback(
		(d: Document): Saver => {
			const id = d.id;
			const editorOf = () =>
				docIdRef.current === id ? editorRef.current : null;
			return createDocSaver(d, {
				save: (content, ifMatch) =>
					updateDocument(projectId, id, { content }, { ifMatch }),
				load: () => getDocument(projectId, id),
				editorBlocks: () => editorOf()?.blocks(),
				isPeerSave: (hash) => editorOf()?.isPeerSave(hash) ?? false,
				onSaved: (saved) => editorOf()?.announceSaved(saved.content_hash),
				wait: (ms) => new Promise((resolve) => setTimeout(resolve, ms)),
			});
		},
		[projectId],
	);
	const startEditing = useCallback(
		(d: Document, asked: boolean) => {
			setDirty(false);
			setSession({ docId: d.id, saver: makeSaver(d), asked });
		},
		[makeSaver, setDirty],
	);
	const stopEditing = useCallback(() => {
		setDirty(false);
		setSession(null);
	}, [setDirty]);

	// There is nothing to read in an empty document, so it opens for editing.
	// Decided once per doc: closing the editor of an empty one keeps it closed.
	const openedDocRef = useRef<string>(undefined);
	useEffect(() => {
		if (!doc || doc.id !== docId || !editable) return;
		if (openedDocRef.current === docId) return;
		openedDocRef.current = docId;
		if (!doc.content?.length) startEditing(doc, false);
	}, [doc, docId, editable, startEditing]);

	// One warning per doc about an outside change that the person's edit
	// conflicts with: another doc's save must not close it.
	const conflictToastsRef = useRef(new Map<string, string>());
	const closeConflictToast = useCallback((id: string) => {
		const toastId = conflictToastsRef.current.get(id);
		if (toastId) toast.close(toastId);
		conflictToastsRef.current.delete(id);
	}, []);

	const updateMutation = useMutation({
		// The doc id travels with the request: the page is reused when another
		// doc is opened, and a save still in flight must not land on that one.
		mutationFn: (vars: {
			docId: string;
			content: unknown[] | null;
			saver: Saver;
			/** editsRef when the request was made. */
			edits: number;
			/** Go back to reading once it is saved. */
			close: boolean;
			/** The outside change the person chose their version over. */
			keepMine?: Document;
		}) =>
			vars.keepMine
				? vars.saver.keepMine(vars.content, vars.keepMine)
				: vars.saver.save(vars.content),
		onSuccess: (updated, vars) => {
			closeConflictToast(vars.docId);
			// Before going back to reading, which shows this.
			qc.setQueryData(docQueryKeys.detail(projectId, vars.docId), updated);
			// A conflict reported after this save was queued left "Unsaved" up;
			// this save carries the text, unless the person typed since.
			if (vars.docId === docIdRef.current && vars.edits === editsRef.current) {
				setDirty(false);
				if (vars.close) setSession(null);
			}
			invalidateDocLists(updated.folder_id);
		},
		onError: (err, vars) => {
			// Not saved: the editor must not treat this text as stored.
			if (vars.docId === docIdRef.current) {
				setDirty(true);
				editorRef.current?.saveFailed();
			}
			if (err instanceof DocConflictError) {
				// Nothing was saved and the editor still holds the person's text.
				// Say so, and let them choose; never overwrite on their behalf.
				// Also when another doc was opened meanwhile: the toast then is
				// the person's only way to still save this text.
				closeConflictToast(vars.docId);
				conflictToastsRef.current.set(
					vars.docId,
					toast.add({
						type: "warning",
						title: t("docs.editorPage.conflict.title"),
						description: t("docs.editorPage.conflict.description"),
						timeout: 0,
						actionProps: {
							children: t("docs.editorPage.conflict.keepMine"),
							onClick: () =>
								updateMutation.mutate({
									...vars,
									edits: editsRef.current,
									keepMine: err.server,
								}),
						},
					}),
				);
				return;
			}
			if (!isDocLockedError(err)) {
				// What the global handler did before this had an onError: a 401
				// goes to the login flow, anything else gets the error toast.
				if (getHttpStatus(err) !== 401) notifyError(err);
				return;
			}
			// Locked after it was opened. Not retried: the edit is dropped and
			// the editor goes read-only.
			if (vars.docId === docIdRef.current) {
				setDirty(false);
				showEditNotSaved();
			}
			markDocLocked(qc, projectId, vars.docId);
		},
	});

	const lockMutation = useMutation({
		mutationFn: (sourceLocked: boolean) =>
			updateDocument(projectId, docId, { source_locked: sourceLocked }),
		onSuccess: (updated) => {
			qc.setQueryData(docQueryKeys.detail(projectId, docId), updated);
			// The tree shows a lock glyph on locked copies.
			invalidateDocLists(updated.folder_id);
		},
	});

	// The Update button saves and goes back to reading; Mod+S saves and stays.
	const closeOnSaveRef = useRef(false);
	const update = useCallback(
		(close: boolean) => {
			closeOnSaveRef.current = close;
			if (editorRef.current?.save()) return;
			// Nothing to save, or typed and taken back.
			if (close) stopEditing();
			else setDirty(false);
		},
		[stopEditing, setDirty],
	);
	const handleContentSave = (blocks: unknown[] | null) => {
		if (!session) return;
		updateMutation.mutate({
			docId,
			content: blocks,
			saver: session.saver,
			edits: editsRef.current,
			close: closeOnSaveRef.current,
		});
	};
	const saving = updateMutation.isPending;

	useEffect(() => {
		const handler = (e: KeyboardEvent) => {
			if ((e.ctrlKey || e.metaKey) && e.key === "s") {
				e.preventDefault();
				if (editing && !saving) update(false);
			}
		};
		window.addEventListener("keydown", handler);
		return () => window.removeEventListener("keydown", handler);
	}, [editing, saving, update]);

	const handleEdit = useCallback(() => {
		editsRef.current++;
		setDirty(true);
	}, [setDirty]);

	// Unsaved text is only thrown away once the person says so, whichever way
	// they leave: Close, a navigation, or a host that closes the pane. For a
	// reload or a closed tab the browser asks.
	const [pendingLeave, setPendingLeave] = useState<(() => void) | null>(null);
	const blocker = useBlocker({
		shouldBlockFn: leavesPage,
		disabled: !unsaved,
		withResolver: true,
	});
	const leave = useCallback<LeaveDocument>(
		(go) => (unsaved ? setPendingLeave(() => go) : go()),
		[unsaved],
	);
	useImperativeHandle(leaveRef, () => leave, [leave]);
	const keepEditing = () => {
		setPendingLeave(null);
		blocker.reset?.();
	};
	const discard = () => {
		stopEditing();
		closeConflictToast(docId);
		setPendingLeave(null);
		pendingLeave?.();
		blocker.proceed?.();
	};

	// The link gives no access by itself: someone who cannot open the project
	// is offered to ask for access instead.
	const [linkCopied, setLinkCopied] = useState(false);
	const copyLink = () => {
		void copyToClipboard(docUrl(projectId, docId)).then((ok) => {
			if (!ok) return;
			setLinkCopied(true);
			setTimeout(() => setLinkCopied(false), 2000);
		});
	};
	const copyLinkLabel = linkCopied
		? t("commentDetail.actions.linkCopied")
		: t("commentDetail.actions.copyLink");

	// A locked managed copy is completed in its repository, not here.
	const canAsk = !!doc && !locked && hasProjectPermission("tasks:write");
	const [asking, setAsking] = useState(false);
	const askLabel = t("docs.editorPage.askToComplete.title");

	const togglePanel = (panel: RightPanel) => {
		setRightPanel((prev) => (prev === panel ? null : panel));
	};

	// Folder breadcrumb for this document (root first), fetched as a path for
	// just this folder rather than from the whole folder tree.
	const { data: folderPath = [] } = useQuery(
		docFolderPathQueryOptions(projectId, doc?.folder_id),
	);

	// The same location as in Files (project > Documentation > folders >
	// document), each folder opening in Files, when the caller may read files;
	// otherwise just the docs folders.
	const canReadFiles = hasProjectPermission("files:read");
	const project = useQuery(projectQueryOptions(projectId));
	const filePath = useQuery({
		...fileNodePathQueryOptions({ projectId }, docId),
		enabled: canReadFiles && !!doc,
	});
	const openInFiles = (folder?: string) =>
		void navigate({
			to: "/projects/$projectId/files",
			params: { projectId },
			search: { folder } as never,
		});
	const crumbs: PathCrumb[] =
		canReadFiles && filePath.data
			? [
					{
						key: "project",
						label: project.data?.name ?? "",
						onSelect: () => openInFiles(),
					},
					// The path ends with the document itself, shown by its title.
					...filePath.data.slice(0, -1).map((n) => ({
						key: n.id,
						label: n.name,
						onSelect: () => openInFiles(n.id),
					})),
					{ key: "doc", label: doc?.title ?? "" },
				]
			: [
					...folderPath.map((f) => ({ key: f.id, label: f.name })),
					{ key: "doc", label: doc?.title ?? "" },
				];

	if (isError && !editing) {
		if (isForbiddenError(docError)) {
			return (
				<div className="flex flex-1 flex-col items-center justify-center p-6">
					<NoPermissionState
						title={t("docs.editorPage.noPermission.title")}
						description={t("docs.editorPage.noPermission.description")}
					/>
				</div>
			);
		}
		return (
			<div className="flex flex-1 flex-col items-center justify-center gap-4 text-muted-foreground">
				<div className="flex size-14 items-center justify-center rounded-xl bg-muted/50">
					<AlertCircle className="size-7 text-muted-foreground/90" />
				</div>
				<div className="text-center">
					<p className="text-base font-semibold text-foreground/80">
						{t("docs.editorPage.notFound.title")}
					</p>
					<p className="text-sm mt-1.5 text-muted-foreground">
						{t("docs.editorPage.notFound.description")}
					</p>
					<div className="mt-3 flex justify-center">
						<ReportIssueButton error={docError} />
					</div>
				</div>
			</div>
		);
	}

	const headerActions = (
		<div className="flex items-center gap-2 shrink-0">
			{unsaved && !saving && (
				<span className="text-xs text-muted-foreground/90">
					{t("docs.editorPage.unsaved")}
				</span>
			)}
			{saving && (
				<span className="text-xs text-muted-foreground/90">
					{t("docs.editorPage.saving")}
				</span>
			)}
			{!unsaved && updateMutation.data?.id === docId && (
				<span className="text-xs text-muted-foreground/90 flex items-center gap-1">
					<Check className="size-3 text-success" />
					{t("docs.editorPage.saved")}
				</span>
			)}
			{editing && (
				<Button
					variant="ghost"
					size="sm"
					disabled={saving}
					onClick={() => leave(stopEditing)}
				>
					{t("docs.editorPage.close")}
				</Button>
			)}
			{/* One button for both, so it keeps the focus when it changes. */}
			{(editable || editing) && doc && (
				<Button
					size="sm"
					variant={editing ? "default" : "outline"}
					disabled={saving}
					focusableWhenDisabled
					onClick={() => (editing ? update(true) : startEditing(doc, true))}
				>
					{editing ? t("docs.editorPage.update") : t("docs.editorPage.edit")}
				</Button>
			)}

			{canAsk && (
				<Button
					variant="ghost"
					size="icon"
					className="size-7 text-muted-foreground/90 hover:text-foreground hover:bg-muted/60 transition-all duration-150"
					title={askLabel}
					aria-label={askLabel}
					onClick={() => setAsking(true)}
				>
					<UserPlus className="size-3.5" />
				</Button>
			)}
			<Button
				variant="ghost"
				size="icon"
				className="size-7 text-muted-foreground/90 hover:text-foreground hover:bg-muted/60 transition-all duration-150"
				title={t("docs.editorPage.downloadMarkdown")}
				aria-label={t("docs.editorPage.downloadMarkdown")}
				// The file is named after the title, which is not known until the
				// document has loaded.
				disabled={!doc}
				onClick={() =>
					void downloadDocMarkdown(
						projectId,
						docId,
						`${doc?.title || "Untitled"}.md`,
					).catch((error) => notifyError(error))
				}
			>
				<Download className="size-3.5" />
			</Button>
			<Button
				variant="ghost"
				size="icon"
				className="size-7 text-muted-foreground/90 hover:text-foreground hover:bg-muted/60 transition-all duration-150"
				title={copyLinkLabel}
				aria-label={copyLinkLabel}
				onClick={copyLink}
			>
				{linkCopied ? (
					<Check className="size-3.5 text-success" />
				) : (
					<Link2 className="size-3.5" />
				)}
			</Button>
			<Button
				variant="ghost"
				size="icon"
				className={cn(
					"size-7 text-muted-foreground/90 hover:text-foreground hover:bg-muted/60 transition-all duration-150",
					rightPanel === "activity" && "bg-muted/40 text-foreground",
				)}
				title={t("docs.editorPage.commentsAndActivity")}
				aria-label={t("docs.editorPage.commentsAndActivity")}
				onClick={() => togglePanel("activity")}
			>
				<MessageSquare className="size-3.5" />
			</Button>
		</div>
	);

	return (
		<div className="flex flex-col h-full min-h-0">
			{/* ── Header bar ───────────────────────────────────────────────── */}
			{headerSlot === undefined && (
				<div className="flex items-center justify-between px-4 py-2 bg-muted/20 border-b border-border/50 shrink-0 gap-3 min-w-0">
					<PathBreadcrumb crumbs={crumbs} loading={!doc} />

					{headerActions}
				</div>
			)}
			{headerSlot && createPortal(headerActions, headerSlot)}

			{/* ── Body: editor + optional right panel ──────────────────────── */}
			{/* Below `lg` the row itself scrolls as one column (editor, then the
			    activity pane stacked under it) instead of two independently
			    scrolling panes side by side — same pattern as task-detail's own
			    layout (index.tsx). DocActivityPane is self-responsive
			    (`w-full lg:w-(--activity-pane-width)`, user-resizable), so it needs no
			    extra width wrapper here. */}
			<div className="flex flex-1 min-w-0 min-h-0 flex-col overflow-y-auto lg:flex-row lg:overflow-hidden">
				{/* Editor area */}
				<div className="lg:flex-1 lg:overflow-y-auto [scrollbar-gutter:stable]">
					<div className="max-w-7xl mx-auto px-8 py-7">
						{doc && (
							<ManagedCopyBanner
								source={doc.source}
								locked={locked}
								// Locking drops the text being edited.
								canWrite={canWrite && !editing}
								onToggleLock={(next) => lockMutation.mutate(next)}
								pending={lockMutation.isPending}
							/>
						)}
						{doc && (
							<DocEditor
								// Going back to reading, for a lock too, remounts the editor
								// from the stored content, so text that was discarded or
								// refused does not stay on screen.
								key={editing ? "edit" : "read"}
								ref={editorRef}
								content={doc.content}
								editable={editing}
								autoFocus={session?.asked}
								onSave={handleContentSave}
								onEdit={handleEdit}
								projectId={projectId}
								docId={docId}
							/>
						)}

						{!doc && (
							<div className="space-y-6">
								<div className="space-y-3">
									<Skeleton className="h-4 w-full" />
									<Skeleton className="h-4 w-11/12" />
									<Skeleton className="h-4 w-5/6" />
								</div>
								<div className="space-y-3">
									<Skeleton className="h-4 w-full" />
									<Skeleton className="h-4 w-3/4" />
								</div>
								<div className="space-y-3">
									<Skeleton className="h-4 w-full" />
									<Skeleton className="h-4 w-11/12" />
									<Skeleton className="h-4 w-4/5" />
									<Skeleton className="h-4 w-2/3" />
								</div>
							</div>
						)}

						{/* Bottom breathing room */}
						<div className="h-8" />
					</div>
				</div>

				{/* Right panel: activity */}
				{rightPanel === "activity" && doc && (
					<DocActivityPane
						projectId={projectId}
						docId={docId}
						canEdit={canWrite}
						// The lock covers content and title; comments stay open. An
						// open editor would not show what a revert restored.
						canRevert={editable && !editing}
					/>
				)}
			</div>

			{asking && doc && (
				<AskToCompleteDialog
					projectId={projectId}
					doc={doc}
					onClose={() => setAsking(false)}
				/>
			)}

			<AlertDialog
				open={!!pendingLeave || blocker.status === "blocked"}
				onOpenChange={(open) => !open && keepEditing()}
			>
				<AlertDialogContent>
					<AlertDialogHeader>
						<AlertDialogTitle>
							{t("layout.viewSettings.unsavedTitle")}
						</AlertDialogTitle>
						<AlertDialogDescription>
							{t("docs.editorPage.discardDescription")}
						</AlertDialogDescription>
					</AlertDialogHeader>
					<AlertDialogFooter>
						<AlertDialogCancel>
							{t("layout.viewSettings.keepEditing")}
						</AlertDialogCancel>
						<AlertDialogAction variant="destructive" onClick={discard}>
							{t("layout.viewSettings.discard")}
						</AlertDialogAction>
					</AlertDialogFooter>
				</AlertDialogContent>
			</AlertDialog>
		</div>
	);
}
