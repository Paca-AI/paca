import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { ArrowDown, ArrowUp } from "lucide-react";
import { useTranslation } from "react-i18next";
import { Button } from "@/components/ui/button";
import {
	type MenuSection,
	parseMenuOrder,
	swapWithNeighbour,
	withMenuOrder,
} from "@/lib/interactions-menu";
import { notifyError } from "@/lib/notify";
import { projectQueryOptions, updateProject } from "@/lib/project-api";
import { type ProjectPage, parseHiddenPages } from "@/lib/project-pages";
import { cn } from "@/lib/utils";

/** The page of settings.pages.hidden each section belongs to. */
const SECTION_PAGE: Record<MenuSection, ProjectPage> = {
	timeline: "timeline",
	backlog: "backlog",
	open_sprints: "sprints",
	planned_sprints: "sprints",
	completed_sprints: "sprints",
};

/**
 * Project-level order of the sections of the Interactions menu in the sidebar.
 * It is the same for everyone in the project; each move is saved at once. A
 * section whose page the project hides stays in the list, dimmed and marked
 * hidden, so it keeps its place for when the page is shown again.
 */
export function InteractionsMenuSetting({
	projectId,
	canEdit,
}: {
	projectId: string;
	canEdit: boolean;
}) {
	const { t } = useTranslation("projects");
	const { t: tShell } = useTranslation("appShell");
	const queryClient = useQueryClient();
	const { data: project } = useQuery(projectQueryOptions(projectId));
	const order = parseMenuOrder(project?.settings);
	const hiddenPages = parseHiddenPages(project?.settings);

	const labels: Record<MenuSection, string> = {
		timeline: tShell("interactions.timeline"),
		backlog: tShell("interactions.productBacklog"),
		open_sprints: t("settings.interactionsMenu.openSprints"),
		planned_sprints: tShell("interactions.plannedSprints"),
		completed_sprints: tShell("interactions.completedSprints"),
	};

	const mutation = useMutation({
		meta: { success: "updated", subject: "projectInfo" },
		// PATCH replaces the whole settings object, so send every existing key.
		mutationFn: (next: MenuSection[]) =>
			updateProject(projectId, {
				settings: withMenuOrder(project?.settings, next),
			}),
		onSuccess: async () => {
			await queryClient.invalidateQueries({
				queryKey: projectQueryOptions(projectId).queryKey,
			});
		},
		onError: (err) =>
			notifyError(err, t("settings.interactionsMenu.updateFailed")),
	});

	const disabled = !canEdit || !project || mutation.isPending;

	return (
		<div className="rounded-xl border border-border/60 bg-card p-6 mt-4">
			<h3 className="font-[Syne] text-base font-semibold">
				{t("settings.interactionsMenu.title")}
			</h3>
			<p className="text-xs text-muted-foreground mt-0.5">
				{t("settings.interactionsMenu.description")}
			</p>
			<ol className="mt-4 divide-y divide-border/60 rounded-lg border border-border/60">
				{order.map((section, index) => (
					<li
						key={section}
						className="flex items-center gap-3 px-3 py-1.5 text-sm"
					>
						<span className="w-4 text-xs tabular-nums text-muted-foreground">
							{index + 1}
						</span>
						<span
							className={cn(
								"min-w-0 flex-1 truncate",
								hiddenPages.includes(SECTION_PAGE[section]) &&
									"text-muted-foreground",
							)}
						>
							{labels[section]}
						</span>
						{hiddenPages.includes(SECTION_PAGE[section]) && (
							<span className="shrink-0 text-xs text-muted-foreground">
								{t("settings.interactionsMenu.hidden")}
							</span>
						)}
						<Button
							type="button"
							variant="ghost"
							size="icon-sm"
							aria-label={t("settings.interactionsMenu.moveUp", {
								name: labels[section],
							})}
							disabled={disabled || index === 0}
							onClick={() =>
								mutation.mutate(swapWithNeighbour(order, index, -1))
							}
						>
							<ArrowUp />
						</Button>
						<Button
							type="button"
							variant="ghost"
							size="icon-sm"
							aria-label={t("settings.interactionsMenu.moveDown", {
								name: labels[section],
							})}
							disabled={disabled || index === order.length - 1}
							onClick={() =>
								mutation.mutate(swapWithNeighbour(order, index, 1))
							}
						>
							<ArrowDown />
						</Button>
					</li>
				))}
			</ol>
		</div>
	);
}
