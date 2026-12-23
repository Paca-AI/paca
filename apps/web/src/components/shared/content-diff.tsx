import { GitBranch } from "lucide-react";
import { useMemo } from "react";
import { useTranslation } from "react-i18next";
import {
	Dialog,
	DialogContent,
	DialogHeader,
	DialogTitle,
} from "@/components/ui/dialog";
import {
	collapseUnchangedContext,
	type DiffLine,
	diffBlockNoteContent,
} from "@/lib/diff-utils";
import { cn } from "@/lib/utils";

interface ContentDiffProps {
	oldContent: unknown;
	newContent: unknown;
}

export function DiffCollapsedRow({ count }: { count: number }) {
	const { t } = useTranslation("shared");
	return (
		<div className="flex items-center justify-center px-3 py-1 font-mono text-[11px] text-muted-foreground/90 bg-muted/10 border-y border-border/50">
			{t("contentDiff.collapsedLines", { count })}
		</div>
	);
}

export function DiffLineRow({ line }: { line: DiffLine }) {
	const { t } = useTranslation("shared");
	return (
		<div
			className={cn(
				"flex gap-2 px-3 py-0.5 font-mono text-xs leading-5",
				line.type === "added" && "bg-success/10 text-success",
				line.type === "removed" && "bg-destructive/10 text-destructive",
				line.type === "unchanged" && "text-muted-foreground/90",
			)}
		>
			<span className="select-none w-3 shrink-0 text-center">
				{line.type === "added" ? "+" : line.type === "removed" ? "-" : " "}
			</span>
			<span className="break-all whitespace-pre-wrap min-w-0">
				{line.text || (
					<span className="italic opacity-40">
						{line.type === "unchanged" ? t("contentDiff.emptyLine") : ""}
					</span>
				)}
			</span>
		</div>
	);
}

export function ContentDiff({ oldContent, newContent }: ContentDiffProps) {
	const { t } = useTranslation("shared");
	const lines = useMemo(
		() => diffBlockNoteContent(oldContent, newContent),
		[oldContent, newContent],
	);
	const hasChanges = lines.some((l) => l.type !== "unchanged");
	// Collapse long unchanged runs down to a few lines of context around each
	// change — a small edit to a long doc/task description shouldn't render
	// every unchanged paragraph around it.
	const rows = useMemo(() => collapseUnchangedContext(lines), [lines]);

	if (!hasChanges) {
		return (
			<div className="flex flex-col items-center py-8 text-muted-foreground/90">
				<GitBranch className="size-5 mb-2" />
				<p className="text-xs font-medium">{t("contentDiff.noDifferences")}</p>
			</div>
		);
	}

	return (
		<div className="rounded-lg border border-border/50 overflow-hidden bg-muted/5">
			{rows.map((row, idx) =>
				row.type === "collapsed" ? (
					// biome-ignore lint/suspicious/noArrayIndexKey: stable diff output
					<DiffCollapsedRow key={idx} count={row.count} />
				) : (
					// biome-ignore lint/suspicious/noArrayIndexKey: stable diff output
					<DiffLineRow key={idx} line={row} />
				),
			)}
		</div>
	);
}

interface ContentDiffDialogProps {
	open: boolean;
	onOpenChange: (open: boolean) => void;
	oldContent: unknown;
	newContent: unknown;
	title?: string;
}

export function ContentDiffDialog({
	open,
	onOpenChange,
	oldContent,
	newContent,
	title,
}: ContentDiffDialogProps) {
	const { t } = useTranslation("shared");
	const resolvedTitle = title ?? t("contentDiff.changeDiff");
	return (
		<Dialog open={open} onOpenChange={onOpenChange}>
			<DialogContent
				flush
				className="max-w-2xl max-h-[80vh] flex flex-col gap-0 overflow-hidden"
			>
				<DialogHeader className="px-5 py-4 border-b border-border/50 shrink-0">
					<DialogTitle className="flex items-center gap-2 text-sm">
						<GitBranch className="size-4 text-muted-foreground/90" />
						{resolvedTitle}
					</DialogTitle>
				</DialogHeader>
				<div className="flex items-center gap-4 px-5 py-2 border-b border-border/50 bg-muted/10 shrink-0">
					<span className="flex items-center gap-1.5 text-xs text-destructive/80">
						<span className="font-mono font-bold">-</span>{" "}
						{t("contentDiff.removed")}
					</span>
					<span className="flex items-center gap-1.5 text-xs text-success/80">
						<span className="font-mono font-bold">+</span>{" "}
						{t("contentDiff.added")}
					</span>
				</div>
				<div className="flex-1 min-h-0 overflow-y-auto p-4">
					<ContentDiff oldContent={oldContent} newContent={newContent} />
				</div>
			</DialogContent>
		</Dialog>
	);
}
