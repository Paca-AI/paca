import { ShieldCheckIcon, ShieldQuestionIcon, ShieldXIcon } from "lucide-react";
import { useEffect, useId, useRef, useState } from "react";
import { useTranslation } from "react-i18next";
import { useChat } from "@/components/chat/chat-context";
import { revealHidden } from "@/components/chat/reveal-hidden";
import {
	getToolDiffs,
	ToolFallbackDiffs,
} from "@/components/chat/tool-fallback";
import type { ChatPermissionPart } from "@/components/chat/types";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { cn } from "@/lib/utils";

// An accepted answer is only on its way: the agent's own computer confirms it,
// normally within a second. If that computer is offline nothing comes back and
// the request stays open, so after this long it can be answered again.
const CONFIRMATION_WAIT_MS = 5000;

const isRejection = (kind: string | undefined) =>
	kind?.startsWith("reject") ?? false;

/** The request as the agent sent it: everything, hidden characters included. */
function PermissionDetails({ part }: { part: ChatPermissionPart }) {
	const { t } = useTranslation("projects");
	const diffs = getToolDiffs(part.artifact)?.map((d) => ({
		path: d.path && revealHidden(d.path),
		oldText: d.oldText && revealHidden(d.oldText),
		newText: revealHidden(d.newText),
	}));
	const { text, command, input, rest, paths } = part;
	if (!(text || command || input || rest || diffs || paths.length)) {
		return <p>{t("agents.permission.noDetails")}</p>;
	}
	return (
		<>
			{text && (
				<p className="break-words whitespace-pre-wrap">{revealHidden(text)}</p>
			)}
			{[command && `$ ${command}`, input, rest].map(
				(code) =>
					code && (
						<pre
							key={code}
							className="rounded-md bg-muted/50 p-2.5 text-xs break-words whitespace-pre-wrap text-foreground/90"
						>
							{revealHidden(code)}
						</pre>
					),
			)}
			{diffs && <ToolFallbackDiffs diffs={diffs} />}
			{paths.length > 0 && (
				<ul className="font-mono text-xs break-all text-muted-foreground">
					{paths.map((path) => (
						<li key={path}>{revealHidden(path)}</li>
					))}
				</ul>
			)}
		</>
	);
}

/** An agent's request to do something, with the answers it offers. */
export function PermissionRequestCard({ part }: { part: ChatPermissionPart }) {
	const { t } = useTranslation("projects");
	const { isRunning, permissions } = useChat();
	const titleId = useId();
	const cardRef = useRef<HTMLElement>(null);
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

	const answer = async (optionId: string) => {
		if (!permissions) return;
		// The buttons go away once it is answered; keep the focus with the card.
		cardRef.current?.focus();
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
		const option = revealHidden(chosen?.name ?? outcome.optionId);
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
			ref={cardRef}
			tabIndex={-1}
			data-slot="permission-request"
			aria-labelledby={titleId}
			className={cn(
				"my-1.5 flex w-full min-w-0 max-w-full flex-col gap-2 rounded-md border bg-muted/30 p-3 text-sm outline-none",
				waiting ? "border-primary/50" : "border-border/50",
			)}
		>
			<div className="flex items-start gap-2 font-medium">
				<Icon
					aria-hidden="true"
					className={cn(
						"mt-0.5 size-4 shrink-0",
						waiting ? "text-primary" : "text-muted-foreground",
					)}
				/>
				<span
					id={titleId}
					className="min-w-0 flex-1 break-words whitespace-pre-wrap"
				>
					{part.title
						? t("agents.permission.title", { action: revealHidden(part.title) })
						: t("agents.permission.titleOnly")}
				</span>
				{part.kind && (
					<Badge variant="outline">{revealHidden(part.kind)}</Badge>
				)}
			</div>
			<PermissionDetails part={part} />
			{waiting && permissions?.canAnswer && (
				<div className="flex min-w-0 flex-wrap gap-1.5">
					{part.options.map((option) => (
						<Button
							key={option.optionId}
							type="button"
							size="sm"
							variant={
								isRejection(option.kind)
									? "outline"
									: option.kind === "allow_always"
										? "secondary"
										: "default"
							}
							disabled={sending || confirming}
							className="h-auto min-w-0 max-w-full py-1.5 text-start break-words whitespace-normal"
							onClick={() => void answer(option.optionId)}
						>
							{revealHidden(option.name)}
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
