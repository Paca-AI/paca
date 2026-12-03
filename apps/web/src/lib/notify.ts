import { toast } from "@/components/ui/toast";
import i18n from "@/i18n";
import {
	ApiErrorCode,
	getApiErrorCode,
	getApiErrorDetails,
	getApiErrorMessage,
	isForbiddenError,
} from "@/lib/api-error";
import { draftFromError, openIssue } from "@/lib/feedback";
import { isFeedbackEnabledCached } from "@/lib/settings-api";

/**
 * A translated description for API errors whose server message would
 * otherwise show in English wherever the error surfaces (board drag, status
 * picker, automation), or null to fall back to the server's message.
 */
function localizedErrorDescription(error: unknown): string | null {
	const code = getApiErrorCode(error);
	if (code === ApiErrorCode.TaskBlockedByOpenTasks) {
		const numbers = getApiErrorDetails(error)?.blocking_task_numbers ?? "";
		const list = numbers
			.split(",")
			.filter(Boolean)
			.map((n) => `#${n}`)
			.join(", ");
		return i18n.t("common.errors.taskBlockedByOpenTasks", { tasks: list });
	}
	if (code === ApiErrorCode.TaskLinkCycle) {
		return i18n.t("common.errors.taskLinkCycle");
	}
	return null;
}

/**
 * Error toast. When there is an underlying `error` it also offers a
 * "Report this issue" button that opens a pre-filled GitHub issue (same
 * feature as the error screens) — unless an admin turned feedback off, or the
 * error is a 403, which is an access decision rather than a bug.
 *
 * `title` is the translated headline; `description` defaults to the server's
 * message, if any.
 */
export function showErrorToast({
	title,
	description,
	error,
}: {
	title?: string;
	description?: string;
	error?: unknown;
}): void {
	const canReport =
		error !== undefined &&
		isFeedbackEnabledCached() &&
		!isForbiddenError(error);
	// An explicit empty description suppresses the server message (used when
	// the title already is that message).
	const detail =
		description !== undefined
			? description || undefined
			: error !== undefined
				? (localizedErrorDescription(error) ??
					getApiErrorMessage(error) ??
					undefined)
				: undefined;
	toast.add({
		type: "error",
		title: title ?? i18n.t("common.somethingWentWrong"),
		description: detail,
		timeout: 8000,
		...(canReport
			? {
					actionProps: {
						children: i18n.t("common.reportIssue"),
						onClick: () => openIssue(draftFromError(error)),
					},
				}
			: {}),
	});
}

/**
 * Error toast for components that handle a failure themselves (their own
 * `onError`) but have no form or dialog to show it in.
 */
export function notifyError(error: unknown, title?: string): void {
	showErrorToast({ title, error });
}
