import { useTranslation } from "react-i18next";
import { DefaultEnvironmentSelect } from "@/components/projects/environments/environment-folder-select";
import { InlineNotice } from "@/components/shared/inline-notice";
import { Button } from "@/components/ui/button";
import {
	Dialog,
	DialogContent,
	DialogDescription,
	DialogFooter,
	DialogHeader,
	DialogTitle,
} from "@/components/ui/dialog";
import { Label } from "@/components/ui/label";
import { Spinner } from "@/components/ui/spinner";
import { BundleFileField } from "./bundle-file-field";
import { BundleImportResult } from "./bundle-import-result";
import { BundlePreview } from "./bundle-preview";
import { ProjectRolePicker } from "./project-role-picker";
import { useBundleImport } from "./use-bundle-import";

export function ImportBundleDialog({
	projectId,
	open,
	onOpenChange,
}: {
	projectId: string;
	open: boolean;
	onOpenChange: (open: boolean) => void;
}) {
	const { t } = useTranslation("projects");
	const imp = useBundleImport(projectId);

	function handleOpenChange(nextOpen: boolean) {
		if (!nextOpen && imp.busy) return;
		onOpenChange(nextOpen);
		if (!nextOpen) imp.reset();
	}

	const previewLabel = imp.previewPending
		? t("agents.configBundle.import.previewing")
		: imp.preview
			? t("agents.configBundle.import.previewAgain")
			: t("agents.configBundle.import.preview");

	return (
		<Dialog open={open} onOpenChange={handleOpenChange}>
			<DialogContent className="gap-0 overflow-hidden p-0 sm:max-w-2xl">
				<div className="border-b border-border/50 px-6 py-5">
					<DialogHeader>
						<DialogTitle>{t("agents.configBundle.import.title")}</DialogTitle>
						<DialogDescription>
							{t("agents.configBundle.import.description")}
						</DialogDescription>
					</DialogHeader>
				</div>

				<div className="max-h-[65vh] space-y-5 overflow-y-auto px-6 py-5">
					{imp.result ? (
						<BundleImportResult projectId={projectId} result={imp.result} />
					) : (
						<>
							<BundleFileField
								fileName={imp.fileName}
								error={imp.fileError}
								disabled={imp.busy}
								onFile={(file) => void imp.handleFile(file)}
							/>

							{imp.bundle && (
								<>
									<div className="space-y-1.5">
										<Label>
											{t("agents.configBundle.import.roleLabel")}
											{imp.needsRoles && (
												<>
													{" "}
													<span className="text-destructive">*</span>
												</>
											)}
										</Label>
										<ProjectRolePicker
											projectId={projectId}
											label={t("agents.configBundle.import.roleLabel")}
											values={imp.roleIds}
											onChange={imp.setRoleIds}
											disabled={imp.busy}
										/>
										<p className="text-xs text-muted-foreground">
											{imp.needsRoles && imp.roleIds.length === 0
												? t("agents.configBundle.import.roleRequired")
												: t("agents.configBundle.import.roleHint")}
										</p>
									</div>

									<div className="space-y-1.5">
										<Label>
											{t("agents.configBundle.import.environmentLabel")}
											{imp.needsEnvironment && (
												<>
													{" "}
													<span className="text-destructive">*</span>
												</>
											)}
										</Label>
										<DefaultEnvironmentSelect
											projectId={projectId}
											value={imp.environmentId}
											required={imp.needsEnvironment}
											disabled={imp.busy}
											onChange={imp.setEnvironmentId}
										/>
										<p className="text-xs text-muted-foreground">
											{t("agents.configBundle.import.environmentHint")}
										</p>
									</div>

									{imp.preview && (
										<>
											{imp.dirty && (
												<InlineNotice tone="warning">
													{t("agents.configBundle.import.optionsChanged")}
												</InlineNotice>
											)}
											<BundlePreview
												preview={imp.preview}
												resources={imp.bundle.resources}
												handleOverrides={imp.handleOverrides}
												onHandleOverrideChange={imp.changeHandleOverride}
												disabled={imp.busy}
											/>
										</>
									)}

									{imp.previewError && (
										<InlineNotice tone="error">{imp.previewError}</InlineNotice>
									)}
									{imp.applyError && (
										<InlineNotice tone="error">{imp.applyError}</InlineNotice>
									)}
								</>
							)}
						</>
					)}
				</div>

				<DialogFooter className="mx-0 mb-0 px-6 py-4">
					{imp.result ? (
						<Button type="button" onClick={() => handleOpenChange(false)}>
							{t("agents.configBundle.import.done")}
						</Button>
					) : (
						<>
							<Button
								type="button"
								variant="outline"
								disabled={imp.busy}
								onClick={() => handleOpenChange(false)}
							>
								{t("agents.configBundle.import.cancel")}
							</Button>
							<Button
								type="button"
								variant="outline"
								disabled={!imp.canPreview || imp.busy}
								onClick={imp.runPreview}
							>
								{imp.previewPending && <Spinner className="size-3.5" />}
								{previewLabel}
							</Button>
							<Button
								type="button"
								disabled={
									!imp.preview?.can_apply ||
									imp.dirty ||
									imp.busy ||
									!imp.canPreview
								}
								onClick={imp.runApply}
							>
								{imp.applyPending && <Spinner className="size-3.5" />}
								{imp.applyPending
									? t("agents.configBundle.import.applying")
									: t("agents.configBundle.import.apply")}
							</Button>
						</>
					)}
				</DialogFooter>
			</DialogContent>
		</Dialog>
	);
}
