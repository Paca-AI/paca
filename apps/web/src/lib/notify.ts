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
 * The translated message for a request the server refused because of a
 * workflow rule (a task still blocked by an open one, a dependency loop, a
 * project group with members, a role a group still uses), or null for any other
 * error. These are expected outcomes, not faults: the toast says what the rule
 * is instead of "Something went wrong" and offers no bug report.
 */
function ruleRefusalMessage(error: unknown): string | null {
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
	if (code === ApiErrorCode.ProjectGroupHasMembers) {
		return i18n.t("common.errors.projectGroupHasMembers");
	}
	if (code === ApiErrorCode.ProjectMemberFromGroup) {
		return i18n.t("projects:team.removeDialog.fromGroup");
	}
	if (code === ApiErrorCode.RoleUsedByProjectGroup) {
		return i18n.t("roles:errors.usedByProjectGroup");
	}
	return null;
}

/**
 * Error toast. When there is an underlying `error` it also offers a
 * "Report this issue" button that opens a pre-filled GitHub issue (same
 * feature as the error screens) — unless an admin turned feedback off, or the
 * error is a 403 or a workflow-rule refusal, which are decisions rather than
 * bugs.
 *
 * `title` is the translated headline; `description` defaults to the server's
 * message, if any. A workflow-rule refusal without a `title` is shown as the
 * headline itself.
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
	const refusal = error !== undefined ? ruleRefusalMessage(error) : null;
	const canReport =
		error !== undefined &&
		refusal === null &&
		isFeedbackEnabledCached() &&
		!isForbiddenError(error);
	// An explicit empty description suppresses the server message (used when
	// the title already is that message).
	let detail: string | undefined;
	if (description !== undefined) {
		detail = description || undefined;
	} else if (refusal !== null) {
		// With no caller headline the refusal is the headline, so it is not
		// repeated underneath.
		detail = title !== undefined ? refusal : undefined;
	} else if (error !== undefined) {
		detail = getApiErrorMessage(error) ?? undefined;
	}
	toast.add({
		type: "error",
		title: title ?? refusal ?? i18n.t("common.somethingWentWrong"),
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

/**
 * The confirmation for one saved task, for saves that are not a `useMutation`
 * (those declare `meta: { success: "updated", subject: "task" }` instead).
 */
export function notifyTaskUpdated(): void {
	toast.add({
		type: "success",
		title: i18n.t("common.toast.updated", {
			subject: i18n.t("common.toast.subjects.task"),
		}),
	});
}
