import type { ComponentProps } from "react";
import { type PaneTab, PaneTabsProvider } from "@/components/shared/pane-tabs";
import { usePluginAccess } from "@/lib/plugins/access";
import { RemoteComponent } from "@/lib/plugins/loader";
import { usePluginRegistry } from "@/lib/plugins/registry";
import { TaskActivityPane } from "./activity-pane";

/**
 * `TaskActivityPane` with the `task.detail.tab` extension point: every plugin
 * registration becomes a tab next to Activity.
 */
export function TaskActivityPaneWithTabs(
	props: ComponentProps<typeof TaskActivityPane>,
) {
	const { projectId, taskId, canEdit } = props;
	const { getRegistrations } = usePluginRegistry();
	const canAccess = usePluginAccess(projectId);
	const registrations = projectId
		? getRegistrations("task.detail.tab").filter(
				(reg) => !reg.hidden && canAccess(reg),
			)
		: [];

	const tabs: PaneTab[] = registrations.map((reg) => ({
		id: `${reg.pluginId}:${reg.component}`,
		label: reg.label,
		content: (
			<RemoteComponent
				registration={reg}
				componentProps={{ projectId, taskId, canEdit }}
			/>
		),
	}));

	return (
		<PaneTabsProvider tabs={tabs} resetKey={`${projectId}:${taskId}`}>
			<TaskActivityPane {...props} />
		</PaneTabsProvider>
	);
}
