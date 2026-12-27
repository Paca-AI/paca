import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { FolderKanban, Plus } from "lucide-react";
import { useState } from "react";
import { useTranslation } from "react-i18next";
import { Button } from "@/components/ui/button";
import {
	Dialog,
	DialogClose,
	DialogContent,
	DialogDescription,
	DialogFooter,
	DialogHeader,
	DialogTitle,
} from "@/components/ui/dialog";
import { Input } from "@/components/ui/input";
import { Label } from "@/components/ui/label";
import { OptionSelect } from "@/components/ui/option-select";
import { Spinner } from "@/components/ui/spinner";
import { Textarea } from "@/components/ui/textarea";
import { usePermissions } from "@/hooks/use-permissions";
import { ApiErrorCode, getApiErrorCode } from "@/lib/api-error";
import { createProject } from "@/lib/project-api";
import {
	canAddProjectsTo,
	projectGroupsQueryOptions,
} from "@/lib/project-group-api";
import { cn } from "@/lib/utils";

/** Mirrors the backend suggestPrefix logic: first letter of each word (up to 4)
 *  or first 4 chars of a single word, uppercased. */
function suggestPrefix(name: string): string {
	const clean = name.replace(/[^a-zA-Z0-9 ]/g, " ").trim();
	const words = clean.split(/\s+/).filter(Boolean);
	if (words.length === 0) return "";
	if (words.length === 1) return words[0].slice(0, 4).toUpperCase();
	return words
		.slice(0, 4)
		.map((w) => w[0])
		.join("")
		.toUpperCase();
}

export function CreateProjectDialog({
	open,
	onOpenChange,
}: {
	open: boolean;
	onOpenChange: (open: boolean) => void;
}) {
	const { t } = useTranslation("shared");
	const queryClient = useQueryClient();
	const [name, setName] = useState("");
	const [description, setDescription] = useState("");
	const [prefix, setPrefix] = useState("");
	const { hasPermission } = usePermissions();
	const { data: allGroups } = useQuery(projectGroupsQueryOptions);
	const groups = allGroups?.filter(canAddProjectsTo) ?? [];
	// "" stands for no group, which takes the workspace-wide right to create.
	const [groupId, setGroupId] = useState("");
	const [groupError, setGroupError] = useState<string | null>(null);
	const hasGroupField = groups.length > 0 || !!groupError;
	const mustPickGroup = hasGroupField && !hasPermission("projects:create");
	const groupHint = groupId
		? t("home.createDialog.groupAccess")
		: mustPickGroup
			? t("home.createDialog.groupRequired")
			: null;
	const [prefixTouched, setPrefixTouched] = useState(false);
	const [nameError, setNameError] = useState<string | null>(null);
	const [prefixError, setPrefixError] = useState<string | null>(null);
	const [error, setError] = useState<string | null>(null);

	const reset = () => {
		setName("");
		setDescription("");
		setPrefix("");
		setGroupId("");
		setGroupError(null);
		setPrefixTouched(false);
		setNameError(null);
		setPrefixError(null);
		setError(null);
	};

	const mutation = useMutation({
		meta: { success: "created", subject: "project" },
		mutationFn: () => {
			if (!name.trim()) throw new Error("name_required");
			return createProject({
				name: name.trim(),
				description: description.trim() || undefined,
				task_id_prefix: prefixTouched ? prefix.trim() || undefined : undefined,
				project_group_id: groupId || undefined,
			});
		},
		onSuccess: async () => {
			await queryClient.invalidateQueries({ queryKey: ["projects"] });
			onOpenChange(false);
			reset();
		},
		onError: (err: unknown) => {
			setNameError(null);
			setPrefixError(null);
			setGroupError(null);
			setError(null);
			if ((err as Error).message === "name_required") {
				setNameError(t("home.createDialog.errors.nameRequired"));
				return;
			}
			const code = getApiErrorCode(err);
			if (code === ApiErrorCode.ProjectNameTaken) {
				setNameError(t("home.createDialog.errors.nameTaken"));
				return;
			}
			if (code === ApiErrorCode.ProjectNameInvalid) {
				setNameError(t("home.createDialog.errors.nameInvalid"));
				return;
			}
			if (code === ApiErrorCode.ProjectPrefixTaken) {
				setPrefixError(t("home.createDialog.errors.prefixTaken"));
				return;
			}
			if (code === ApiErrorCode.ProjectPrefixInvalid) {
				setPrefixError(t("home.createDialog.errors.prefixInvalid"));
				return;
			}
			if (code === ApiErrorCode.ProjectGroupNotFound) {
				setGroupId("");
				setGroupError(t("home.createDialog.errors.groupNotFound"));
				void queryClient.invalidateQueries({
					queryKey: projectGroupsQueryOptions.queryKey,
				});
				return;
			}
			setError(t("home.createDialog.errors.generic"));
		},
	});

	const canSubmit = !mutation.isPending && !(mustPickGroup && !groupId);

	return (
		<Dialog
			open={open}
			onOpenChange={(o) => {
				if (mutation.isPending) return;
				onOpenChange(o);
				if (!o) reset();
			}}
		>
			<DialogContent className="sm:max-w-md">
				<DialogHeader>
					<div className="flex size-10 items-center justify-center rounded-xl bg-primary/10 mb-2">
						<FolderKanban className="size-5 text-primary" />
					</div>
					<DialogTitle className="font-[Syne]">
						{t("home.createDialog.title")}
					</DialogTitle>
					<DialogDescription>
						{t("home.createDialog.description")}
					</DialogDescription>
				</DialogHeader>
				<div className="space-y-4">
					<div className="space-y-1.5">
						<Label htmlFor="project-name">
							{t("home.createDialog.nameLabel")}
						</Label>
						<Input
							id="project-name"
							value={name}
							onChange={(e) => {
								const val = e.target.value;
								setName(val);
								setNameError(null);
								if (!prefixTouched) {
									setPrefix(suggestPrefix(val));
									setPrefixError(null);
								}
							}}
							placeholder={t("home.createDialog.namePlaceholder")}
							autoFocus
							className={
								nameError
									? "border-destructive focus-visible:ring-destructive/30"
									: ""
							}
							onKeyDown={(e) => {
								if (e.key === "Enter" && canSubmit) mutation.mutate();
							}}
						/>
						{nameError ? (
							<p className="text-xs text-destructive">{nameError}</p>
						) : null}
					</div>
					<div className="space-y-1.5">
						<Label htmlFor="project-prefix">
							{t("home.createDialog.prefixLabel")}{" "}
							<span className="text-muted-foreground font-normal">
								{t("home.createDialog.prefixHint")}
							</span>
						</Label>
						<div className="flex items-center gap-2">
							<Input
								id="project-prefix"
								value={prefix}
								onChange={(e) => {
									setPrefix(
										e.target.value
											.toUpperCase()
											.replace(/[^A-Z0-9]/g, "")
											.slice(0, 10),
									);
									setPrefixTouched(true);
									setPrefixError(null);
								}}
								placeholder={t("home.createDialog.prefixPlaceholder")}
								className={cn(
									"font-[JetBrains_Mono,monospace] uppercase w-32",
									prefixError
										? "border-destructive focus-visible:ring-destructive/30"
										: "",
								)}
								maxLength={10}
							/>
							{prefix ? (
								<span className="text-xs text-muted-foreground">
									{t("home.createDialog.prefixExampleLead")}{" "}
									<span className="font-[JetBrains_Mono,monospace] font-semibold text-foreground">
										{prefix}-1
									</span>
									,{" "}
									<span className="font-[JetBrains_Mono,monospace] font-semibold text-foreground">
										{prefix}-2
									</span>
									…
								</span>
							) : null}
						</div>
						{prefixError ? (
							<p className="text-xs text-destructive">{prefixError}</p>
						) : null}
					</div>
					{hasGroupField ? (
						<div className="space-y-1.5">
							<Label htmlFor="project-group">
								{t("home.createDialog.groupLabel")}
							</Label>
							<OptionSelect
								id="project-group"
								className="w-full"
								// Would hide the "no group" option, whose value is empty.
								placeholder={
									mustPickGroup ? t("home.createDialog.chooseGroup") : undefined
								}
								aria-describedby={groupHint ? "project-group-hint" : undefined}
								value={groupId}
								onValueChange={(id) => {
									setGroupId(id);
									setGroupError(null);
								}}
								options={[
									...(mustPickGroup
										? []
										: [{ value: "", label: t("home.createDialog.noGroup") }]),
									...groups.map((g) => ({ value: g.id, label: g.name })),
								]}
							/>
							{groupHint ? (
								<p
									id="project-group-hint"
									className="text-xs text-muted-foreground"
								>
									{groupHint}
								</p>
							) : null}
							{groupError ? (
								<p className="text-xs text-destructive">{groupError}</p>
							) : null}
						</div>
					) : null}
					<div className="space-y-1.5">
						<Label htmlFor="project-description">
							{t("home.createDialog.descriptionLabel")}{" "}
							<span className="text-muted-foreground font-normal">
								{t("home.createDialog.optionalHint")}
							</span>
						</Label>
						<Textarea
							id="project-description"
							value={description}
							onChange={(e) => setDescription(e.target.value)}
							placeholder={t("home.createDialog.descriptionPlaceholder")}
							rows={3}
							className="resize-none"
						/>
					</div>
					{error ? (
						<p className="text-xs text-destructive bg-destructive/10 rounded-lg px-3 py-2">
							{error}
						</p>
					) : null}
				</div>
				<DialogFooter>
					<DialogClose
						render={
							<Button
								variant="outline"
								size="sm"
								disabled={mutation.isPending}
							/>
						}
					>
						{t("home.createDialog.cancel")}
					</DialogClose>
					<Button
						size="sm"
						disabled={!canSubmit || !name.trim()}
						onClick={() => mutation.mutate()}
						className="gap-1.5 shadow-sm shadow-primary/20"
					>
						{mutation.isPending ? (
							<Spinner aria-hidden="true" className="size-3.5" />
						) : (
							<Plus className="size-3.5" />
						)}
						{t("home.createDialog.submit")}
					</Button>
				</DialogFooter>
			</DialogContent>
		</Dialog>
	);
}
