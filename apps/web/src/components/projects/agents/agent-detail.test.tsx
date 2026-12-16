import { fireEvent, screen, waitFor } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { beforeEach, describe, expect, it, vi } from "vitest";
import { renderWithQueries } from "@/test/render-with-queries";

const agentApi = vi.hoisted(() => ({
	addSkill: vi.fn(),
	addGlobalSkill: vi.fn(),
}));

vi.mock("@/lib/agent-api", async () => {
	const actual =
		await vi.importActual<typeof import("@/lib/agent-api")>("@/lib/agent-api");
	return {
		...actual,
		addSkill: agentApi.addSkill,
		addGlobalSkill: agentApi.addGlobalSkill,
	};
});

import { AddSkillDialog } from "./agent-detail";

const AGENT_ID = "agent-1";
const PROJECT_ID = "proj-1";

function renderDialog({
	projectId = PROJECT_ID,
	onOpenChange = vi.fn(),
}: {
	/** `null` renders a global agent (no project). */
	projectId?: string | null;
	onOpenChange?: (open: boolean) => void;
} = {}) {
	const view = renderWithQueries(
		<AddSkillDialog
			projectId={projectId ?? undefined}
			agentId={AGENT_ID}
			open
			onOpenChange={onOpenChange}
		/>,
	);
	return { ...view, onOpenChange };
}

function skillContentTextarea() {
	return screen.getByPlaceholderText(/Code Reviewer/);
}

beforeEach(() => {
	vi.resetAllMocks();
	agentApi.addSkill.mockResolvedValue(undefined);
	agentApi.addGlobalSkill.mockResolvedValue(undefined);
});

describe("AddSkillDialog layout", () => {
	it("caps the dialog height at the viewport and scrolls its body internally", () => {
		renderDialog();

		const dialog = screen.getByRole("dialog");
		expect(dialog).toHaveClass(
			"flex",
			"flex-col",
			"max-h-[calc(100dvh_-_2rem)]",
			"overflow-hidden",
		);

		const body = dialog.querySelector('[data-slot="skill-dialog-body"]');
		expect(body).not.toBeNull();
		expect(body).toHaveClass("min-h-0", "flex-1", "overflow-y-auto");
	});

	it("is wider on desktop while still fitting narrow viewports", () => {
		renderDialog();

		const dialog = screen.getByRole("dialog");
		expect(dialog).toHaveClass(
			"max-w-[calc(100%-2rem)]",
			"sm:max-w-[min(42rem,calc(100%_-_2rem))]",
		);
		expect(dialog).not.toHaveClass("sm:max-w-sm");
		expect(dialog).not.toHaveClass("max-w-md");
	});

	it("keeps the skill content textarea at a fixed, bounded height with internal scroll", () => {
		renderDialog();

		const textarea = skillContentTextarea();
		expect(textarea).toHaveClass(
			"field-sizing-fixed",
			"h-64",
			"max-h-[min(24rem,45dvh)]",
			"min-h-32",
			"resize-y",
			"overflow-y-auto",
		);
		expect(textarea).not.toHaveClass("field-sizing-content");
	});

	it("keeps long skill content inside the bounded textarea", () => {
		renderDialog();

		const longContent = Array.from(
			{ length: 400 },
			(_, index) => `## Section ${index}\n${"x".repeat(200)}`,
		).join("\n");
		const textarea = skillContentTextarea();

		fireEvent.change(textarea, { target: { value: longContent } });

		expect(textarea).toHaveValue(longContent);
		expect(textarea).toHaveClass(
			"field-sizing-fixed",
			"max-h-[min(24rem,45dvh)]",
			"overflow-y-auto",
		);
		expect(screen.getByRole("dialog")).toHaveClass(
			"max-h-[calc(100dvh_-_2rem)]",
		);
	});
});

describe("AddSkillDialog behaviour", () => {
	it("submits inline skill content for a project agent and closes", async () => {
		const user = userEvent.setup();
		const { onOpenChange } = renderDialog();

		await user.type(
			screen.getByPlaceholderText("code-reviewer"),
			"code-reviewer",
		);
		await user.type(skillContentTextarea(), "# Code Reviewer");
		await user.click(screen.getByRole("button", { name: "Add skill" }));

		await waitFor(() =>
			expect(agentApi.addSkill).toHaveBeenCalledWith(PROJECT_ID, AGENT_ID, {
				skill_name: "code-reviewer",
				skill_source: "inline",
				skill_content: "# Code Reviewer",
				source_url: null,
			}),
		);
		expect(agentApi.addGlobalSkill).not.toHaveBeenCalled();
		expect(onOpenChange).toHaveBeenCalledWith(false);
	});

	it("submits to the global agent endpoint when there is no project", async () => {
		const user = userEvent.setup();
		const { onOpenChange } = renderDialog({ projectId: null });

		await user.type(
			screen.getByPlaceholderText("code-reviewer"),
			"code-reviewer",
		);
		await user.click(screen.getByRole("button", { name: "Add skill" }));

		await waitFor(() =>
			expect(agentApi.addGlobalSkill).toHaveBeenCalledWith(AGENT_ID, {
				skill_name: "code-reviewer",
				skill_source: "inline",
				skill_content: "",
				source_url: null,
			}),
		);
		expect(agentApi.addSkill).not.toHaveBeenCalled();
		expect(onOpenChange).toHaveBeenCalledWith(false);
	});

	it("hides the bounded textarea when the source is a URL", async () => {
		const user = userEvent.setup();
		renderDialog();

		await user.click(screen.getByRole("combobox"));
		await user.click(await screen.findByRole("option", { name: "GitHub URL" }));

		expect(
			screen.queryByPlaceholderText(/Code Reviewer/),
		).not.toBeInTheDocument();
		expect(
			screen.getByPlaceholderText(
				"https://github.com/org/skills/blob/main/SKILL.md",
			),
		).toBeInTheDocument();
	});

	it("closes without submitting when Cancel is clicked", async () => {
		const user = userEvent.setup();
		const { onOpenChange } = renderDialog();

		await user.click(screen.getByRole("button", { name: "Cancel" }));

		expect(onOpenChange).toHaveBeenCalledWith(false);
		expect(agentApi.addSkill).not.toHaveBeenCalled();
	});
});
