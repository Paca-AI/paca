import { beforeEach, describe, expect, it, vi } from "vitest";
import { toast } from "@/components/ui/toast";

const feedback = vi.hoisted(() => ({ enabled: true, openIssue: vi.fn() }));
vi.mock("@/lib/settings-api", () => ({
	isFeedbackEnabledCached: () => feedback.enabled,
}));
vi.mock("@/lib/feedback", () => ({
	draftFromError: (e: unknown) => ({ kind: "bug", title: String(e) }),
	openIssue: feedback.openIssue,
}));

import { notifyError, showErrorToast } from "./notify";

function lastToast() {
	const spy = vi.mocked(toast.add);
	return spy.mock.calls[spy.mock.calls.length - 1]?.[0] as {
		type: string;
		title: string;
		description?: string;
		actionProps?: { children: string; onClick: () => void };
	};
}

describe("error toasts", () => {
	beforeEach(() => {
		vi.restoreAllMocks();
		vi.spyOn(toast, "add").mockReturnValue("id");
		feedback.enabled = true;
		feedback.openIssue.mockClear();
	});

	it("offers a report button that opens a pre-filled issue", () => {
		const err = new Error("boom");
		notifyError(err, "Could not save");
		const t = lastToast();
		expect(t.type).toBe("error");
		expect(t.title).toBe("Could not save");
		expect(t.actionProps?.children).toBe("Report this issue");
		t.actionProps?.onClick();
		expect(feedback.openIssue).toHaveBeenCalledWith({
			kind: "bug",
			title: "Error: boom",
		});
	});

	it("has no report button when feedback is turned off", () => {
		feedback.enabled = false;
		notifyError(new Error("boom"));
		expect(lastToast().actionProps).toBeUndefined();
	});

	it("has no report button for a permission (403) error", () => {
		notifyError({ response: { status: 403 } });
		expect(lastToast().actionProps).toBeUndefined();
	});

	it("has no report button when there is no underlying error", () => {
		showErrorToast({ title: "Couldn't copy to the clipboard" });
		expect(lastToast().actionProps).toBeUndefined();
	});

	it("uses the server message as the description, or none when suppressed", () => {
		const err = { response: { status: 400, data: { error: "Name is taken" } } };
		notifyError(err);
		expect(lastToast().description).toBe("Name is taken");
		showErrorToast({ title: "Name is taken", description: "", error: err });
		expect(lastToast().description).toBeUndefined();
	});

	it("shows a workflow-rule refusal as the headline, without a bug report", () => {
		const blocked = {
			response: {
				status: 409,
				data: {
					error: "task is blocked",
					error_code: "TASK_BLOCKED_BY_OPEN_TASKS",
					error_details: { blocking_task_numbers: "3,7" },
				},
			},
		};
		notifyError(blocked);
		let t = lastToast();
		expect(t.title).toContain("#3, #7");
		expect(t.title).not.toBe("Something went wrong");
		expect(t.description).toBeUndefined();
		expect(t.actionProps).toBeUndefined();

		// A caller's own headline keeps the refusal as the detail.
		notifyError(blocked, "Could not move the task");
		t = lastToast();
		expect(t.title).toBe("Could not move the task");
		expect(t.description).toContain("#3, #7");
		expect(t.actionProps).toBeUndefined();

		notifyError({
			response: { status: 409, data: { error_code: "TASK_LINK_CYCLE" } },
		});
		t = lastToast();
		expect(t.title).toMatch(/loop/i);
		expect(t.actionProps).toBeUndefined();

		notifyError({
			response: {
				status: 409,
				data: { error_code: "PROJECT_GROUP_HAS_MEMBERS" },
			},
		});
		t = lastToast();
		expect(t.title).toMatch(/still has members/);
		expect(t.actionProps).toBeUndefined();

		for (const [error_code, text] of [
			["PROJECT_MEMBER_FROM_GROUP", /can only be removed there/],
			["ROLE_USED_BY_PROJECT_GROUP", /used in a project group/],
		] as const) {
			notifyError({ response: { status: 409, data: { error_code } } });
			t = lastToast();
			expect(t.title).toMatch(text);
			expect(t.actionProps).toBeUndefined();
		}
	});
});
