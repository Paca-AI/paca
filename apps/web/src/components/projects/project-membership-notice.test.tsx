import { render, screen } from "@testing-library/react";
import type { ReactNode } from "react";
import { describe, expect, it, vi } from "vitest";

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

import { ProjectMembershipNotice } from "./project-membership-notice";

describe("ProjectMembershipNotice", () => {
	it("explains that a workspace-wide role does not make the caller a member", () => {
		render(<ProjectMembershipNotice projectId="p1" action="chat" />);
		expect(
			screen.getByText("You're not a member of this project"),
		).toBeInTheDocument();
		expect(screen.getByRole("note")).toHaveTextContent(
			/super admin's full access, doesn't make you a member/,
		);
		expect(
			screen.getByRole("link", { name: "Add yourself on the Team page" }),
		).toHaveAttribute("href", "/projects/p1/team");
	});

	it("names commenting for the comment composer", () => {
		render(<ProjectMembershipNotice projectId="p1" action="comment" />);
		expect(screen.getByRole("note")).toHaveTextContent(
			/^.*Commenting needs a project membership/,
		);
	});
});
