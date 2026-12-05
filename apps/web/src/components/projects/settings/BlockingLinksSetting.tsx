import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { useTranslation } from "react-i18next";
import { Switch } from "@/components/ui/switch";
import { notifyError } from "@/lib/notify";
import { projectQueryOptions, updateProject } from "@/lib/project-api";

/** projects.settings key read by the API (see TaskLinkRepository.ProjectEnforcesBlockingLinks). */
export const ENFORCE_BLOCKING_LINKS_KEY = "enforce_blocking_links";

/**
 * Project-level switch: when on, a task cannot move to a done status while a
 * task that blocks it is still open. Off by default so existing projects keep
 * today's behaviour.
 */
export function BlockingLinksSetting({
	projectId,
	canEdit,
}: {
	projectId: string;
	canEdit: boolean;
}) {
	const { t } = useTranslation("projects");
	const queryClient = useQueryClient();
	const { data: project } = useQuery(projectQueryOptions(projectId));
	const enabled = project?.settings?.[ENFORCE_BLOCKING_LINKS_KEY] === true;

	const mutation = useMutation({
		meta: { success: "updated", subject: "projectInfo" },
		// PATCH replaces the whole settings object, so send every existing key.
		mutationFn: (next: boolean) =>
			updateProject(projectId, {
				settings: {
					...(project?.settings ?? {}),
					[ENFORCE_BLOCKING_LINKS_KEY]: next,
				},
			}),
		onSuccess: async () => {
			await queryClient.invalidateQueries({
				queryKey: projectQueryOptions(projectId).queryKey,
			});
		},
		onError: (err) =>
			notifyError(err, t("settings.blockingLinks.updateFailed")),
	});

	return (
		<div className="rounded-xl border border-border/60 bg-card p-6 mt-4">
			<div className="flex items-start justify-between gap-4">
				<div className="min-w-0">
					<h3 className="font-[Syne] text-base font-semibold">
						{t("settings.blockingLinks.title")}
					</h3>
					<p className="text-xs text-muted-foreground mt-0.5">
						{t("settings.blockingLinks.description")}
					</p>
				</div>
				<Switch
					aria-label={t("settings.blockingLinks.title")}
					checked={enabled}
					disabled={!canEdit || !project || mutation.isPending}
					onCheckedChange={(next) => mutation.mutate(next)}
				/>
			</div>
		</div>
	);
}
