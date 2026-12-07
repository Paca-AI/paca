import { screen, waitFor } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { beforeEach, describe, expect, it, vi } from "vitest";
import type * as ProjectApi from "@/lib/project-api";

const { api, state } = vi.hoisted(() => ({
	api: {
		updateProject: vi.fn(),
	},
	state: {
		project: {} as Record<string, unknown>,
	},
}));

vi.mock("@/components/shared/avatar-upload", () => ({
	AvatarUpload: () => null,
}));

vi.mock("@/lib/project-api", async () => {
	const actual = await vi.importActual<typeof ProjectApi>("@/lib/project-api");
	return {
		...actual,
		projectQueryOptions: (projectId: string) => ({
			queryKey: ["projects", projectId],
			queryFn: async () => state.project,
		}),
		updateProject: api.updateProject,
	};
});

import { renderWithQueries } from "@/test/render-with-queries";
import { GeneralSettings } from "./GeneralSettings";

function makeProject(overrides: Record<string, unknown> = {}) {
	return {
		id: "p1",
		name: "Project",
		description: "Description",
		task_id_prefix: "PROJ",
		settings: {},
		jev_configured: false,
		jev_base_url: "",
		jev_model: "",
		...overrides,
	};
}

async function renderSettings() {
	state.project = makeProject();
	const view = renderWithQueries(<div />);
	view.client.setQueryData(["projects", "p1"], state.project);
	view.rerender(<GeneralSettings projectId="p1" canEdit />);
	return view;
}

beforeEach(() => {
	api.updateProject.mockReset();
});

describe("GeneralSettings", () => {
	it("explains when updating the project is forbidden", async () => {
		api.updateProject.mockRejectedValue({
			response: {
				status: 403,
				data: { error_code: "FORBIDDEN" },
			},
		});
		await renderSettings();

		await userEvent.clear(screen.getByLabelText(/Task ID prefix/));
		const save = screen.getByRole("button", { name: "Save changes" });
		expect(save).toBeEnabled();
		await userEvent.click(save);
		await waitFor(() =>
			expect(api.updateProject).toHaveBeenCalledWith("p1", {
				name: "Project",
				description: "Description",
				task_id_prefix: undefined,
			}),
		);
		expect(
			await screen.findByText(
				"You don't have permission to edit this project.",
			),
		).toBeInTheDocument();
		expect(
			screen.queryByText("Failed to update project. Please try again."),
		).not.toBeInTheDocument();
	});
});
