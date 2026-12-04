import { useInfiniteQuery } from "@tanstack/react-query";
import { useTranslation } from "react-i18next";

import { Button } from "@/components/ui/button";
import { Switch } from "@/components/ui/switch";
import { projectsInfiniteQueryOptions } from "@/lib/project-api";

/** A global agent's project allowlist. `null` means unrestricted; an empty
 *  list means the agent is allowed in no project. Selected projects the viewer
 *  cannot see are not listed, but stay selected. */
export function AllowedProjectsField({
	value,
	onChange,
	disabled,
}: {
	value: string[] | null;
	onChange: (value: string[] | null) => void;
	disabled: boolean;
}) {
	const { t } = useTranslation("projects");
	const { data, hasNextPage, isFetchingNextPage, fetchNextPage } =
		useInfiniteQuery({
			...projectsInfiniteQueryOptions(),
			enabled: value !== null,
		});
	const projects = data?.pages.flatMap((p) => p.items) ?? [];

	return (
		<div className="space-y-3">
			<div className="flex items-center justify-between gap-3">
				<div>
					<p className="text-sm font-medium">
						{t("agents.detail.overview.restrictProjectsLabel")}
					</p>
					<p className="text-xs text-muted-foreground">
						{t("agents.detail.overview.restrictProjectsHint")}
					</p>
				</div>
				<Switch
					aria-label={t("agents.detail.overview.restrictProjectsLabel")}
					checked={value !== null}
					onCheckedChange={(on) => onChange(on ? [] : null)}
					disabled={disabled}
				/>
			</div>
			{value !== null && (
				<div className="space-y-2">
					<p className="text-xs text-muted-foreground">
						{t("agents.detail.overview.allowedProjectsSelected", {
							count: value.length,
						})}
					</p>
					<div className="max-h-48 space-y-1 overflow-y-auto rounded-md border p-2">
						{projects.map((project) => (
							<label
								key={project.id}
								className="flex items-center gap-2 text-sm"
							>
								<input
									type="checkbox"
									checked={value.includes(project.id)}
									onChange={(e) =>
										onChange(
											e.target.checked
												? [...value, project.id]
												: value.filter((id) => id !== project.id),
										)
									}
									disabled={disabled}
								/>
								{project.name}
							</label>
						))}
						{hasNextPage && (
							<Button
								variant="ghost"
								size="sm"
								onClick={() => void fetchNextPage()}
								disabled={isFetchingNextPage}
							>
								{t("agents.detail.overview.loadMoreProjects")}
							</Button>
						)}
					</div>
				</div>
			)}
		</div>
	);
}
