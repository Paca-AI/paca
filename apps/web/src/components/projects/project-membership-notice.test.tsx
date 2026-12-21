import { render, screen } from "@testing-library/react";
import type { ReactNode } from "react";
import { beforeEach, describe, expect, it, vi } from "vitest";

vi.mock("@tanstack/react-router", () => ({
	Link: ({
		children,
		to,
		params,
	}: {
		children: ReactNode;
		to: string;
		params: { projectId: string };
	}) => <a href={to.replace("$projectId", params.projectId)}>{children}</a>,
}));

const { granted } = vi.hoisted(() => ({
	granted: { actions: [] as string[] },
}));
const has = (action: string) =>
	granted.actions.includes("*") || granted.actions.includes(action);

vi.mock("@/hooks/use-permissions", () => ({
	usePermissions: () => ({ hasPermission: has, isLoading: false }),
}));
vi.mock("@/hooks/use-project-permissions", () => ({
	useProjectPermissions: () => ({
		hasProjectPermission: () => false,
		isLoading: false,
	}),
}));
vi.mock("@/hooks/use-can-assign-project-role", () => ({
	useCanAssignProjectRole: () => ({
		canAssignRoles: has("roles:assign"),
		isLoading: false,
	}),
}));

import { ProjectMembershipNotice } from "./project-membership-notice";

describe("ProjectMembershipNotice", () => {
	beforeEach(() => {
		granted.actions = ["*"];
	});

	it("explains that a workspace-wide role does not make the caller a member", () => {
		render(<ProjectMembershipNotice projectId="p1" action="chat" />);
		expect(
			screen.getByText("You're not a member of this project"),
		).toBeInTheDocument();
		expect(screen.getByRole("note")).toHaveTextContent(
			/super admin's full access, doesn't make you a member/,
		);
	});

	it("links a caller who may add members to the Team page", () => {
		render(<ProjectMembershipNotice projectId="p1" action="chat" />);
		expect(
			screen.getByRole("link", { name: "Add yourself on the Team page" }),
		).toHaveAttribute("href", "/projects/p1/team");
	});

	it("asks a caller who may not add members to ask a project admin", () => {
		granted.actions = ["tasks:write"];
		render(<ProjectMembershipNotice projectId="p1" action="comment" />);
		expect(screen.getByRole("note")).toHaveTextContent(
			/Commenting needs a project membership/,
		);
		expect(screen.queryByRole("link")).not.toBeInTheDocument();
		expect(
			screen.getByText("Ask a project admin to add you to the project."),
		).toBeInTheDocument();
	});
});
