import { render, screen } from "@testing-library/react";
import { describe, expect, it, vi } from "vitest";
import type { ConfigBundleResource } from "@/lib/config-bundle-api";
import { BundlePreview } from "./bundle-preview";

const RESOURCE: ConfigBundleResource = {
	key: "agent/reviewer",
	kind: "agent",
	spec: {
		name: "Reviewer",
		handle: "reviewer",
		agent_type: "llm",
	},
};

function renderPreview(
	preview: React.ComponentProps<typeof BundlePreview>["preview"],
	resources: ConfigBundleResource[] = [],
) {
	return render(
		<BundlePreview
			preview={preview}
			resources={resources}
			handleOverrides={{}}
			onHandleOverrideChange={vi.fn()}
		/>,
	);
}

describe("BundlePreview", () => {
	it("renders validation errors when the API returns null resources", () => {
		renderPreview({
			can_apply: false,
			resources: null,
			errors: ["schema: unsupported"],
		});

		expect(screen.getByText("schema: unsupported")).toBeInTheDocument();
	});

	it("renders an Automation resource without a handle override", () => {
		const automation: ConfigBundleResource = {
			key: "automation/Notify",
			kind: "automation",
			spec: { name: "Notify", nodes: [], edges: [] },
		};
		renderPreview(
			{
				can_apply: true,
				resources: [
					{
						key: automation.key,
						kind: "automation",
						name: "Notify",
						handle: "",
						action: "create",
						handle_conflict: false,
					},
				],
			},
			[automation],
		);

		expect(screen.getByText("Notify")).toBeInTheDocument();
		expect(screen.queryByLabelText("New handle")).not.toBeInTheDocument();
	});

	it("keeps the handle override reachable for an intra-bundle collision", () => {
		const error =
			'handle "reviewer" is also used by resources[0] of this bundle';
		renderPreview(
			{
				can_apply: false,
				resources: [
					{
						key: RESOURCE.key,
						handle: "reviewer",
						action: "create",
						handle_conflict: false,
						errors: [error],
					},
				],
			},
			[RESOURCE],
		);

		expect(screen.getByLabelText("New handle")).toBeInTheDocument();
		expect(screen.getByText(error)).toBeInTheDocument();
	});
});
