import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { useTranslation } from "react-i18next";
import { Switch } from "@/components/ui/switch";
import { notifyError } from "@/lib/notify";
import { projectQueryOptions, updateProject } from "@/lib/project-api";
import {
	PROJECT_PAGES,
	type ProjectPage,
	parseHiddenPages,
	withHiddenPages,
} from "@/lib/project-pages";

/** The sidebar's own name for each page. */
export function useProjectPageLabels(): Record<ProjectPage, string> {
	const { t } = useTranslation("projects");
	const { t: tShell } = useTranslation("appShell");
	const { t: tFiles } = useTranslation("files");
	return {
		timeline: tShell("interactions.timeline"),
		backlog: tShell("interactions.productBacklog"),
		sprints: t("settings.pages.sprints"),
		docs: tShell("docs.documentation"),
		files: tFiles("title"),
	};
}

/**
 * Project-level choice of the pages the sidebar shows. A page switched off is
 * hidden for everyone in the project, admins included: it leaves the sidebar,
 * the go-to shortcuts and the start page, and a link to it opens the project's
 * start page. It changes navigation only; roles still decide what data
 * someone may read. Each switch is saved at once.
 */
export function ProjectPagesSetting({
	projectId,
	canEdit,
}: {
	projectId: string;
	canEdit: boolean;
}) {
	const { t } = useTranslation("projects");
	const queryClient = useQueryClient();
	const { data: project } = useQuery(projectQueryOptions(projectId));
	const hidden = parseHiddenPages(project?.settings);
	const labels = useProjectPageLabels();

	const mutation = useMutation({
		meta: { success: "updated", subject: "projectInfo" },
		// PATCH replaces the whole settings object, so send every existing key.
		mutationFn: (next: ProjectPage[]) =>
			updateProject(projectId, {
				settings: withHiddenPages(project?.settings, next),
			}),
		onSuccess: async () => {
			await queryClient.invalidateQueries({
				queryKey: projectQueryOptions(projectId).queryKey,
			});
		},
		onError: (err) => notifyError(err, t("settings.pages.updateFailed")),
	});

	const disabled = !canEdit || !project || mutation.isPending;
	const setShown = (page: ProjectPage, shown: boolean) =>
		mutation.mutate(
			shown ? hidden.filter((other) => other !== page) : [...hidden, page],
		);

	return (
		<div className="rounded-xl border border-border/60 bg-card p-6 mt-4">
			<h3 className="font-[Syne] text-base font-semibold">
				{t("settings.pages.title")}
			</h3>
			<p className="text-xs text-muted-foreground mt-0.5">
				{t("settings.pages.description")}
			</p>
			<ul className="mt-4 divide-y divide-border/60 rounded-lg border border-border/60">
				{PROJECT_PAGES.map((page) => (
					<li
						key={page}
						className="flex items-center justify-between gap-3 px-3 py-2 text-sm"
					>
						<span className="min-w-0 truncate">{labels[page]}</span>
						<Switch
							aria-label={t("settings.pages.show", { name: labels[page] })}
							checked={!hidden.includes(page)}
							disabled={disabled}
							onCheckedChange={(shown) => setShown(page, shown)}
						/>
					</li>
				))}
			</ul>
		</div>
	);
}
