import { ShieldCheckIcon, ShieldQuestionIcon, ShieldXIcon } from "lucide-react";
import { useEffect, useId, useState } from "react";
import { useTranslation } from "react-i18next";
import { useChat } from "@/components/chat/chat-context";
import {
	getToolDiffs,
	ToolFallbackArgs,
	ToolFallbackDiffs,
} from "@/components/chat/tool-fallback";
import type { ChatPermissionPart } from "@/components/chat/types";
import { Button } from "@/components/ui/button";
import { cn } from "@/lib/utils";

// An accepted answer is only on its way: the agent's own computer confirms it,
// normally within a second. If that computer is offline nothing comes back and
// the request stays open, so after this long it can be answered again.
const CONFIRMATION_WAIT_MS = 5000;

const isRejection = (kind: string | undefined) =>
	kind?.startsWith("reject") ?? false;

/** An agent's request to do something, with the answers it offers. */
export function PermissionRequestCard({ part }: { part: ChatPermissionPart }) {
	const { t } = useTranslation("projects");
	const { isRunning, permissions } = useChat();
	const titleId = useId();
	const [sending, setSending] = useState(false);
	const [sent, setSent] = useState(false);
	const [confirming, setConfirming] = useState(false);

	useEffect(() => {
		if (!confirming) return;
		const id = setTimeout(() => setConfirming(false), CONFIRMATION_WAIT_MS);
		return () => clearTimeout(id);
	}, [confirming]);

	const { outcome } = part;
	// A turn that is over closes its requests, even if nobody said so.
	const waiting = !outcome && isRunning;
	const chosen =
		outcome?.type === "selected"
			? part.options.find((o) => o.optionId === outcome.optionId)
			: undefined;
	const rejected = !waiting && (!chosen || isRejection(chosen.kind));
	const diffs = getToolDiffs(part.artifact);

	const answer = async (optionId: string) => {
		if (!permissions) return;
		setSending(true);
		try {
			await permissions.answer(part.requestId, optionId);
			setSent(true);
			setConfirming(true);
		} catch {
			// Reported where the request is made; the person can try again.
		} finally {
			setSending(false);
		}
	};

	const outcomeText = () => {
		if (outcome?.type !== "selected") return t("agents.permission.closed");
		const option = chosen?.name ?? outcome.optionId;
		const name = outcome.answeredBy && permissions?.nameOf(outcome.answeredBy);
		return name
			? t("agents.permission.answeredBy", { name, option })
			: t("agents.permission.answered", { option });
	};

	const Icon = waiting
		? ShieldQuestionIcon
		: rejected
			? ShieldXIcon
			: ShieldCheckIcon;

	return (
		<section
			data-slot="permission-request"
			aria-labelledby={titleId}
			className={cn(
				"my-1.5 flex w-full min-w-0 max-w-full flex-col gap-2 rounded-md border bg-muted/30 p-3 text-sm",
				waiting ? "border-primary/50" : "border-border/50",
			)}
		>
			<p id={titleId} className="flex items-start gap-2 font-medium">
				<Icon
					aria-hidden="true"
					className={cn(
						"mt-0.5 size-4 shrink-0",
						waiting ? "text-primary" : "text-muted-foreground",
					)}
				/>
				<span className="min-w-0 break-words">
					{t("agents.permission.title", { action: part.title })}
				</span>
			</p>
			{diffs ? (
				<ToolFallbackDiffs diffs={diffs} />
			) : (
				<ToolFallbackArgs argsText={part.argsText} />
			)}
			{!diffs && part.paths.length > 0 && (
				<ul className="font-mono text-xs break-all text-muted-foreground">
					{part.paths.map((path) => (
						<li key={path}>{path}</li>
					))}
				</ul>
			)}
			{waiting && permissions?.canAnswer && (
				<div className="flex min-w-0 flex-wrap gap-1.5">
					{part.options.map((option) => (
						<Button
							key={option.optionId}
							type="button"
							size="sm"
							variant={isRejection(option.kind) ? "outline" : "default"}
							disabled={sending || confirming}
							className="h-auto min-w-0 max-w-full py-1.5 text-start break-words whitespace-normal"
							onClick={() => void answer(option.optionId)}
						>
							{option.name}
						</Button>
					))}
				</div>
			)}
			<p role="status" className="text-xs text-muted-foreground empty:hidden">
				{!waiting
					? outcomeText()
					: !permissions?.canAnswer
						? t("agents.permission.waitingForOthers")
						: sent
							? t("agents.permission.sent")
							: null}
			</p>
		</section>
	);
}
