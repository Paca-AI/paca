import { useMutation, useQueryClient } from "@tanstack/react-query";
import { Link } from "@tanstack/react-router";
import { CheckCircle2, KeyRound } from "lucide-react";
import { useState } from "react";
import { useTranslation } from "react-i18next";
import { BundleFileField } from "@/components/projects/agents/bundle-file-field";
import { InlineNotice } from "@/components/shared/inline-notice";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import {
	Dialog,
	DialogContent,
	DialogDescription,
	DialogFooter,
	DialogHeader,
	DialogTitle,
} from "@/components/ui/dialog";
import { Input } from "@/components/ui/input";
import { Label } from "@/components/ui/label";
import { Spinner } from "@/components/ui/spinner";
import { getApiErrorMessage } from "@/lib/api-error";
import {
	applyN8nWorkflow,
	CONFIG_BUNDLE_MAX_FILE_BYTES,
	type N8nImportIssue,
	type N8nImportNode,
	type N8nImportPreview,
	previewN8nWorkflow,
} from "@/lib/config-bundle-api";

const MAX_NAME_LENGTH = 255;

export function ImportN8nDialog({
	projectId,
	open,
	onOpenChange,
}: {
	projectId: string;
	open: boolean;
	onOpenChange: (open: boolean) => void;
}) {
	const { t } = useTranslation("projects");
	const qc = useQueryClient();
	const [fileName, setFileName] = useState("");
	const [fileError, setFileError] = useState<string | null>(null);
	const [workflow, setWorkflow] = useState("");
	const [name, setName] = useState("");

	const previewMutation = useMutation({
		mutationFn: (text: string) =>
			previewN8nWorkflow(projectId, { workflow: text }),
		onSuccess: (next) => setName(next.name),
	});
	const applyMutation = useMutation({
		mutationFn: () =>
			applyN8nWorkflow(projectId, { workflow, name: name.trim() }),
		onSuccess: () =>
			qc.invalidateQueries({
				queryKey: ["projects", projectId, "automations"],
			}),
	});
	const preview = previewMutation.data;
	const result = applyMutation.data;
	const busy = previewMutation.isPending || applyMutation.isPending;
	const nameTaken =
		!!preview?.name_conflict &&
		name.trim().toLowerCase() === preview.name.toLowerCase();
	const convertible =
		!!preview && !preview.unsupported?.length && !preview.errors?.length;

	function reset() {
		setFileName("");
		setFileError(null);
		setWorkflow("");
		setName("");
		previewMutation.reset();
		applyMutation.reset();
	}

	function handleOpenChange(nextOpen: boolean) {
		if (!nextOpen && busy) return;
		onOpenChange(nextOpen);
		if (!nextOpen) reset();
	}

	async function handleFile(file: File | undefined) {
		if (!file) return;
		reset();
		setFileName(file.name);
		if (file.size > CONFIG_BUNDLE_MAX_FILE_BYTES) {
			setFileError(t("agents.configBundle.import.fileTooLarge"));
			return;
		}
		const text = await file.text();
		setWorkflow(text);
		previewMutation.mutate(text);
	}

	const previewError = previewMutation.isError
		? (getApiErrorMessage(previewMutation.error) ??
			t("agents.configBundle.import.previewFailed"))
		: null;

	return (
		<Dialog open={open} onOpenChange={handleOpenChange}>
			<DialogContent flush className="gap-0 overflow-hidden sm:max-w-2xl">
				<div className="border-b border-border/50 px-6 py-5">
					<DialogHeader>
						<DialogTitle>{t("automation.importN8n.title")}</DialogTitle>
						<DialogDescription>
							{t("automation.importN8n.description")}
						</DialogDescription>
					</DialogHeader>
				</div>

				<div className="max-h-[65vh] space-y-5 overflow-y-auto px-6 py-5">
					{result ? (
						<>
							<div className="flex items-center gap-2 text-sm font-semibold">
								<CheckCircle2 className="size-4 text-primary" />
								{t("automation.importN8n.importedTitle")}
							</div>
							{result.automations?.map((automation) => (
								<Link
									key={automation.id}
									to="/projects/$projectId/automation/$automationId"
									params={{ projectId, automationId: automation.id }}
									className="flex items-center justify-between gap-2 rounded-lg border border-border/60 bg-card px-3 py-2 transition-colors hover:bg-muted/40"
								>
									<span className="min-w-0">
										<span className="block truncate text-sm font-medium">
											{automation.name}
										</span>
										<span className="block truncate text-xs text-muted-foreground">
											{t("agents.configBundle.import.automationInactive")}
										</span>
									</span>
									<span className="shrink-0 text-xs text-primary">
										{t("agents.configBundle.import.openAutomation")}
									</span>
								</Link>
							))}
							<SecretList secrets={result.secrets_required} />
						</>
					) : (
						<>
							<BundleFileField
								label={t("automation.importN8n.fileLabel")}
								hint={t("automation.importN8n.fileHint")}
								fileName={fileName}
								error={fileError ?? previewError}
								disabled={busy}
								onFile={(file) => void handleFile(file)}
							/>
							{previewMutation.isPending && (
								<p className="flex items-center gap-2 text-sm text-muted-foreground">
									<Spinner className="size-3.5" />
									{t("agents.configBundle.import.previewing")}
								</p>
							)}
							{preview && (
								<>
									<InlineNotice tone={convertible ? "info" : "warning"}>
										{convertible
											? t("automation.importN8n.ready")
											: t("automation.importN8n.blocked")}
									</InlineNotice>
									<div className="space-y-1.5">
										<Label htmlFor="n8n-automation-name">
											{t("automation.importN8n.nameLabel")}
										</Label>
										<Input
											id="n8n-automation-name"
											value={name}
											maxLength={MAX_NAME_LENGTH}
											disabled={busy}
											aria-invalid={nameTaken}
											onChange={(e) => setName(e.target.value)}
										/>
										{nameTaken && (
											<InlineNotice tone="error">
												{t("automation.importN8n.nameConflict", {
													name: preview.name,
												})}
											</InlineNotice>
										)}
									</div>
									<IssueList
										title={t("automation.importN8n.unsupportedTitle")}
										tone="error"
										issues={[
											...(preview.unsupported ?? []),
											...(preview.errors ?? []).map((message) => ({ message })),
										]}
									/>
									<StepList preview={preview} />
									<IssueList
										title={t("automation.importN8n.warningsTitle")}
										tone="warning"
										issues={preview.warnings ?? []}
									/>
									<SecretList secrets={preview.secrets_required} />
								</>
							)}
							{applyMutation.isError && (
								<InlineNotice tone="error">
									{getApiErrorMessage(applyMutation.error) ??
										t("agents.configBundle.import.applyFailed")}
								</InlineNotice>
							)}
						</>
					)}
				</div>

				<DialogFooter className="px-6 py-4">
					{result ? (
						<Button type="button" onClick={() => handleOpenChange(false)}>
							{t("agents.configBundle.import.done")}
						</Button>
					) : (
						<>
							<Button
								type="button"
								variant="outline"
								disabled={busy}
								onClick={() => handleOpenChange(false)}
							>
								{t("agents.configBundle.import.cancel")}
							</Button>
							<Button
								type="button"
								disabled={!convertible || nameTaken || !name.trim() || busy}
								onClick={() => applyMutation.mutate()}
							>
								{applyMutation.isPending && <Spinner className="size-3.5" />}
								{applyMutation.isPending
									? t("agents.configBundle.import.applying")
									: t("agents.configBundle.importButton")}
							</Button>
						</>
					)}
				</DialogFooter>
			</DialogContent>
		</Dialog>
	);
}

function StepList({ preview }: { preview: N8nImportPreview }) {
	const { t } = useTranslation("projects");
	const names = new Map(preview.nodes.map((node) => [node.key, node.name]));

	function typeLabel(node: N8nImportNode) {
		switch (node.kind) {
			case "trigger":
				return t(`automation.triggerTypes.${node.type}`);
			case "action":
				return t(`automation.actionTypes.${node.type}`);
			case "condition":
				return t("automation.nodeKind.condition");
			default:
				return t("automation.importN8n.notSupported");
		}
	}

	return (
		<div className="space-y-1.5">
			<p className="text-xs font-semibold">
				{t("automation.importN8n.stepsTitle")}
			</p>
			<ul className="space-y-1.5">
				{preview.nodes.map((node) => (
					<li
						key={node.key}
						className="flex items-start justify-between gap-2 rounded-lg border border-border/60 bg-card px-3 py-2"
					>
						<div className="min-w-0">
							<p className="truncate text-sm font-medium">{node.name}</p>
							<p className="truncate text-xs text-muted-foreground">
								{node.source_type}
							</p>
							{preview.edges
								?.filter((edge) => edge.from === node.key)
								.map((edge) => (
									<p
										key={`${edge.source_handle}-${edge.to}`}
										className="truncate text-xs text-muted-foreground"
									>
										{edge.source_handle && `${edge.source_handle} `}→{" "}
										{names.get(edge.to)}
									</p>
								))}
						</div>
						<Badge
							variant={node.kind ? "secondary" : "destructive"}
							className="shrink-0"
						>
							{typeLabel(node)}
						</Badge>
					</li>
				))}
			</ul>
		</div>
	);
}

function IssueList({
	title,
	tone,
	issues,
}: {
	title: string;
	tone: "error" | "warning";
	issues: N8nImportIssue[];
}) {
	if (issues.length === 0) return null;
	const lines = new Set(
		issues.map(({ node, message }) => (node ? `${node}: ${message}` : message)),
	);
	return (
		<div className="space-y-1.5">
			<p className="text-xs font-semibold">{title}</p>
			<InlineNotice tone={tone}>
				<ul className="list-disc space-y-1 pl-4 text-sm">
					{[...lines].map((line) => (
						<li key={line}>{line}</li>
					))}
				</ul>
			</InlineNotice>
		</div>
	);
}

function SecretList({ secrets }: { secrets?: string[] }) {
	const { t } = useTranslation("projects");
	if (!secrets?.length) return null;
	return (
		<div className="space-y-1.5 rounded-lg border border-border/60 bg-muted/30 p-3">
			<p className="flex items-center gap-1.5 text-xs font-semibold">
				<KeyRound className="size-3.5" />
				{t("agents.configBundle.import.secretsTitle")}
			</p>
			<p className="text-xs text-muted-foreground">
				{t("automation.importN8n.secretsHint")}
			</p>
			<div className="flex flex-wrap gap-1.5">
				{secrets.map((secret) => (
					<code
						key={secret}
						className="rounded bg-background px-1.5 py-0.5 font-mono text-xs"
					>
						{secret}
					</code>
				))}
			</div>
		</div>
	);
}
