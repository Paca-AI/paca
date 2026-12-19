import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { useTranslation } from "react-i18next";
import {
	NativeSelect,
	NativeSelectOption,
} from "@/components/ui/native-select";
import { notifyError } from "@/lib/notify";
import { projectQueryOptions, updateProject } from "@/lib/project-api";
import { parseHiddenPages } from "@/lib/project-pages";
import {
	parseStartPage,
	START_PAGE_KEY,
	START_PAGE_PROJECT_PAGE,
	START_PAGES,
	type StartPage,
} from "@/lib/project-start-page";

/**
 * Project-level choice of the screen the project opens on. Timeline unless
 * set, so existing projects keep opening where they did. A page the project
 * hides can't be chosen; one chosen before it was hidden stays selected, with
 * a note that the project opens elsewhere until it is shown again.
 */
export function StartPageSetting({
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
	const startPage = parseStartPage(project?.settings);
	const hiddenPages = parseHiddenPages(project?.settings);
	const isHidden = (page: StartPage) =>
		hiddenPages.includes(START_PAGE_PROJECT_PAGE[page]);

	const labels: Record<StartPage, string> = {
		timeline: tShell("interactions.timeline"),
		sprint: t("settings.startPage.sprint"),
		backlog: tShell("interactions.productBacklog"),
	};

	const mutation = useMutation({
		meta: { success: "updated", subject: "projectInfo" },
		// PATCH replaces the whole settings object, so send every existing key.
		mutationFn: (next: StartPage) =>
			updateProject(projectId, {
				settings: { ...(project?.settings ?? {}), [START_PAGE_KEY]: next },
			}),
		onSuccess: async () => {
			await queryClient.invalidateQueries({
				queryKey: projectQueryOptions(projectId).queryKey,
			});
		},
		onError: (err) => notifyError(err, t("settings.startPage.updateFailed")),
	});

	return (
		<div className="rounded-xl border border-border/60 bg-card p-6 mt-4">
			<div className="flex items-start justify-between gap-4">
				<div className="min-w-0">
					<h3 className="font-[Syne] text-base font-semibold">
						{t("settings.startPage.title")}
					</h3>
					<p className="text-xs text-muted-foreground mt-0.5">
						{t("settings.startPage.description")}
					</p>
				</div>
				<NativeSelect
					aria-label={t("settings.startPage.title")}
					className="shrink-0"
					value={startPage}
					disabled={!canEdit || !project || mutation.isPending}
					onChange={(e) =>
						mutation.mutate(
							parseStartPage({ [START_PAGE_KEY]: e.target.value }),
						)
					}
				>
					{START_PAGES.map((page) => (
						<NativeSelectOption
							key={page}
							value={page}
							disabled={isHidden(page)}
						>
							{isHidden(page)
								? t("settings.startPage.hiddenOption", { name: labels[page] })
								: labels[page]}
						</NativeSelectOption>
					))}
				</NativeSelect>
			</div>
			{isHidden(startPage) && (
				<p className="text-xs text-muted-foreground mt-3">
					{t("settings.startPage.hiddenNote")}
				</p>
			)}
		</div>
	);
}
