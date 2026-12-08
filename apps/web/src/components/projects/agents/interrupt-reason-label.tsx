import { AlertTriangle } from "lucide-react";
import { useTranslation } from "react-i18next";
import type { ConversationInterruptReason } from "@/lib/agent-api";
import { cn } from "@/lib/utils";

/**
 * Why a conversation's last turn was cut short (its `interrupt_reason`),
 * shown next to its status in the conversation list and header. The full
 * error, when there is one, is in the tooltip.
 */
export function InterruptReasonLabel({
	reason,
	errorMessage,
	className,
}: {
	reason: ConversationInterruptReason;
	errorMessage?: string | null;
	className?: string;
}) {
	const { t } = useTranslation("projects");
	return (
		<span
			className={cn(
				"flex shrink-0 items-center gap-1 text-amber-600 dark:text-amber-400",
				className,
			)}
			title={errorMessage ?? undefined}
			data-testid="interrupt-reason"
		>
			<AlertTriangle className="size-3" aria-hidden="true" />
			{t(`agents.conversationView.interruptReasons.${reason}`)}
		</span>
	);
}
