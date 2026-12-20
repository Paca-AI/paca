import { KeyRound } from "lucide-react";
import { useTranslation } from "react-i18next";
import { InlineNotice } from "@/components/shared/inline-notice";
import { Badge } from "@/components/ui/badge";
import { Input } from "@/components/ui/input";
import { Label } from "@/components/ui/label";
import type {
	ConfigBundlePreview,
	ConfigBundleResource,
} from "@/lib/config-bundle-api";

function MessageList({ messages }: { messages: string[] }) {
	return (
		<ul className="list-disc space-y-1 pl-4 text-sm">
			{messages.map((message) => (
				<li key={message}>{message}</li>
			))}
		</ul>
	);
}

function agentTypeLabel(type: string | undefined, llm: string, cli: string) {
	if (type === "llm") return llm;
	if (type === "provider_cli") return cli;
	return type ?? "";
}

export function BundlePreview({
	preview,
	resources,
	handleOverrides,
	onHandleOverrideChange,
	disabled,
}: {
	preview: ConfigBundlePreview;
	resources: ConfigBundleResource[];
	/** Original bundle handle -> replacement typed by the importer. */
	handleOverrides: Record<string, string>;
	onHandleOverrideChange: (originalHandle: string, value: string) => void;
	disabled?: boolean;
}) {
	const { t } = useTranslation("projects");
	const resourcesByKey = new Map(resources.map((r) => [r.key, r]));
	const previewResources = preview.resources ?? [];

	return (
		<div className="space-y-4">
			<InlineNotice tone={preview.can_apply ? "info" : "warning"}>
				{preview.can_apply
					? t("agents.configBundle.import.readyToApply")
					: t("agents.configBundle.import.needsAttention")}
			</InlineNotice>

			{preview.errors && preview.errors.length > 0 && (
				<InlineNotice tone="error">
					<MessageList messages={preview.errors} />
				</InlineNotice>
			)}

			{preview.warnings && preview.warnings.length > 0 && (
				<InlineNotice tone="warning">
					<MessageList messages={preview.warnings} />
				</InlineNotice>
			)}

			<div className="space-y-2">
				{previewResources.map((rp) => {
					const resource = resourcesByKey.get(rp.key);
					const isAutomation = resource?.kind === "automation";
					const originalHandle =
						resource?.kind === "agent" ? resource.spec.handle : rp.handle;
					const canRename =
						resource?.kind === "agent" &&
						(rp.handle_conflict ||
							(rp.errors ?? []).some((error) =>
								error.toLowerCase().includes("handle"),
							));
					const typeLabel = isAutomation
						? t("automation.list.title")
						: resource?.kind === "agent"
							? agentTypeLabel(
									resource.spec.agent_type,
									t("agents.configBundle.import.agentTypeLLM"),
									t("agents.configBundle.import.agentTypeProviderCLI"),
								)
							: (rp.kind ?? "");
					return (
						<div
							key={rp.key}
							className="space-y-2 rounded-lg border border-border/60 bg-card p-3"
						>
							<div className="flex items-center justify-between gap-2">
								<div className="min-w-0">
									<p className="truncate text-sm font-medium">
										{resource?.spec.name ?? rp.handle}
									</p>
									<p className="truncate text-xs text-muted-foreground">
										{isAutomation ? rp.name : `@${rp.handle}`}
										{typeLabel ? ` - ${typeLabel}` : ""}
									</p>
								</div>
								<Badge variant="secondary" className="shrink-0">
									{t("agents.configBundle.import.actionCreate")}
								</Badge>
							</div>

							{rp.handle_conflict && (
								<InlineNotice tone="warning">
									{t("agents.configBundle.import.handleConflict", {
										handle: rp.handle,
									})}
								</InlineNotice>
							)}

							{canRename && (
								<div className="space-y-1.5">
									<Label htmlFor={`bundle-handle-${rp.key}`}>
										{t("agents.configBundle.import.newHandleLabel")}
									</Label>
									<Input
										id={`bundle-handle-${rp.key}`}
										value={handleOverrides[originalHandle] ?? ""}
										placeholder={originalHandle}
										disabled={disabled}
										onChange={(e) =>
											onHandleOverrideChange(originalHandle, e.target.value)
										}
									/>
								</div>
							)}

							{rp.errors && rp.errors.length > 0 && (
								<InlineNotice tone="error">
									<MessageList messages={rp.errors} />
								</InlineNotice>
							)}

							{rp.warnings && rp.warnings.length > 0 && (
								<InlineNotice tone="warning">
									<MessageList messages={rp.warnings} />
								</InlineNotice>
							)}
						</div>
					);
				})}
			</div>

			{preview.secrets_required && preview.secrets_required.length > 0 && (
				<div className="space-y-1.5 rounded-lg border border-border/60 bg-muted/30 p-3">
					<p className="flex items-center gap-1.5 text-xs font-semibold">
						<KeyRound className="size-3.5" />
						{t("agents.configBundle.import.secretsTitle")}
					</p>
					<p className="text-xs text-muted-foreground">
						{t("agents.configBundle.import.secretsHint")}
					</p>
					<div className="flex flex-wrap gap-1.5">
						{preview.secrets_required.map((secret) => (
							<code
								key={secret}
								className="rounded bg-background px-1.5 py-0.5 font-mono text-xs"
							>
								{secret}
							</code>
						))}
					</div>
				</div>
			)}
		</div>
	);
}
