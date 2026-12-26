import { expect, it } from "vitest";
import i18n from "@/i18n";
import type { ProjectActivity } from "@/lib/activity-api";
import { describeProjectActivity } from "./describe-project-activity";

const VIA_GROUP = "through the project's group";

it.each([
	["member.added", { role_name: "Editor" }, "as Editor"],
	["member.added", { via_group: true }, VIA_GROUP],
	[
		"member.added",
		{ role_name: "Editor", via_group: true },
		`as Editor · ${VIA_GROUP}`,
	],
	["member.removed", {}, undefined],
	["member.removed", { role_name: "Editor", via_group: true }, VIA_GROUP],
	["project.updated", { changes: ["project_group"] }, "Project group"],
])("%s with %j", (activity_type, content, detail) => {
	const entry = { activity_type, entity_type: "project", content };
	expect(
		describeProjectActivity(
			entry as unknown as ProjectActivity,
			{} as never,
			i18n.getFixedT("en", "projects"),
		).detail,
	).toBe(detail);
});
