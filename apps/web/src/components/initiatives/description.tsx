import { useMutation } from "@tanstack/react-query";
import { useRef, useState } from "react";
import { useTranslation } from "react-i18next";
import {
	CommentDisplay,
	CommentEditor,
	type CommentEditorHandle,
} from "@/components/shared/comment-blocknote";
import { Button } from "@/components/ui/button";
import { type Initiative, updateInitiative } from "@/lib/initiative-api";
import { useInvalidateInitiatives } from "./use-invalidate-initiatives";

/** Why the initiative exists. */
export function Description({
	initiative,
	canWrite,
}: {
	initiative: Initiative;
	canWrite: boolean;
}) {
	const { t } = useTranslation("initiatives");
	const [editing, setEditing] = useState(false);
	const editor = useRef<CommentEditorHandle>(null);
	const invalidate = useInvalidateInitiatives();
	const blocks = initiative.description ?? [];
	const save = useMutation({
		mutationFn: () => {
			const next = editor.current?.getBlocks() ?? [];
			return updateInitiative(initiative.id, {
				description: next.length > 0 ? next : null,
			});
		},
		onSuccess: async () => {
			await invalidate();
			setEditing(false);
		},
	});

	if (editing) {
		return (
			<div className="space-y-2">
				<div className="rounded-xl border border-border/50 bg-card/50 py-2">
					<CommentEditor ref={editor} initialBlocks={blocks} />
				</div>
				<div className="flex justify-end gap-2">
					<Button variant="outline" size="sm" onClick={() => setEditing(false)}>
						{t("actions.cancel")}
					</Button>
					<Button
						size="sm"
						disabled={save.isPending}
						onClick={() => save.mutate()}
					>
						{t("actions.save")}
					</Button>
				</div>
			</div>
		);
	}
	return (
		<div className="rounded-xl border border-border/50 bg-card/50 px-4 py-3">
			{blocks.length > 0 ? (
				<CommentDisplay blocks={blocks} />
			) : (
				!canWrite && (
					<p className="text-sm italic text-muted-foreground">
						{t("detail.noDescription")}
					</p>
				)
			)}
			{canWrite && (
				<button
					type="button"
					onClick={() => setEditing(true)}
					className="flex items-center gap-1.5 py-1 text-sm font-medium text-muted-foreground/90 hover:text-foreground"
				>
					{blocks.length > 0
						? t("detail.editDescription")
						: t("detail.addDescription")}
				</button>
			)}
		</div>
	);
}
