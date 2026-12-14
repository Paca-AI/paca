import { useMutation, useQuery } from "@tanstack/react-query";
import { Check, Plus } from "lucide-react";
import { useDeferredValue, useState } from "react";
import { useTranslation } from "react-i18next";
import { Button } from "@/components/ui/button";
import {
	Dialog,
	DialogContent,
	DialogDescription,
	DialogHeader,
	DialogTitle,
} from "@/components/ui/dialog";
import { Input } from "@/components/ui/input";
import { Spinner } from "@/components/ui/spinner";
import { addInitiativeTask } from "@/lib/initiative-api";
import { listAllTasks } from "@/lib/interaction-api";
import { ProjectSelect } from "./project-select";
import { useInvalidateInitiatives } from "./use-invalidate-initiatives";

const RESULTS = 20;

/** Links epics and tasks, searching one chosen project at a time. */
export function AddWorkDialog({
	initiativeId,
	linkedIds,
	projects,
	initialProjectId = "",
	onClose,
}: {
	initiativeId: string;
	linkedIds: ReadonlySet<string>;
	/** Known participating projects, for their task ID prefixes. */
	projects: { project_id: string; task_id_prefix: string }[];
	initialProjectId?: string;
	onClose: () => void;
}) {
	const { t } = useTranslation("initiatives");
	const [projectId, setProjectId] = useState(initialProjectId);
	const [search, setSearch] = useState("");
	const term = useDeferredValue(search.trim());
	const invalidate = useInvalidateInitiatives();
	// Kept here too: the page's own list may not have caught up yet.
	const [added, setAdded] = useState<ReadonlySet<string>>(new Set());

	const results = useQuery({
		queryKey: ["projects", projectId, "tasks", "initiative-picker", term],
		queryFn: () =>
			listAllTasks(projectId, {
				search: term || undefined,
				pageSize: RESULTS,
			}),
		enabled: !!projectId,
	});
	const prefix = projects.find(
		(p) => p.project_id === projectId,
	)?.task_id_prefix;
	const add = useMutation({
		mutationFn: (taskId: string) =>
			addInitiativeTask(initiativeId, projectId, taskId),
		onSuccess: async (_data, taskId) => {
			setAdded((prev) => new Set(prev).add(taskId));
			await invalidate();
		},
	});

	return (
		<Dialog open onOpenChange={(open) => !open && onClose()}>
			<DialogContent className="sm:max-w-lg">
				<DialogHeader>
					<DialogTitle>{t("work.add")}</DialogTitle>
					<DialogDescription>{t("work.addHint")}</DialogDescription>
				</DialogHeader>
				<div className="flex flex-col gap-3">
					<ProjectSelect
						value={projectId}
						onChange={setProjectId}
						label={t("work.chooseProject")}
					/>
					{projectId && (
						<>
							<Input
								type="search"
								aria-label={t("work.searchTasks")}
								placeholder={t("work.searchTasks")}
								value={search}
								onChange={(e) => setSearch(e.target.value)}
							/>
							<ul className="max-h-72 overflow-y-auto">
								{results.isPending && (
									<li className="flex justify-center py-4">
										<Spinner />
									</li>
								)}
								{results.isError && (
									<li className="py-4 text-center text-sm text-destructive">
										{t("loadError")}
									</li>
								)}
								{results.data?.items.length === 0 && (
									<li className="py-4 text-center text-sm text-muted-foreground">
										{t("work.noResults")}
									</li>
								)}
								{results.data?.items.map((task) => {
									const linked = linkedIds.has(task.id) || added.has(task.id);
									return (
										<li
											key={task.id}
											className="flex items-center gap-2 border-b border-border/40 py-1.5 last:border-0"
										>
											<span className="shrink-0 text-xs font-semibold text-muted-foreground">
												{prefix
													? `${prefix}-${task.task_number}`
													: `#${task.task_number}`}
											</span>
											<span className="min-w-0 flex-1 truncate text-sm">
												{task.title}
											</span>
											<Button
												variant="ghost"
												size="sm"
												disabled={linked || add.isPending}
												aria-label={t(
													linked ? "work.linked" : "work.linkTask",
													{ title: task.title },
												)}
												onClick={() => add.mutate(task.id)}
											>
												{linked ? (
													<Check className="size-3.5" />
												) : (
													<Plus className="size-3.5" />
												)}
											</Button>
										</li>
									);
								})}
							</ul>
						</>
					)}
				</div>
			</DialogContent>
		</Dialog>
	);
}
