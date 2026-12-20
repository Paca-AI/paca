import { useMutation, useQueryClient } from "@tanstack/react-query";
import { useState } from "react";
import { useTranslation } from "react-i18next";
import { invalidateAgentDirectory } from "@/lib/agent-directory";
import { getApiErrorMessage } from "@/lib/api-error";
import {
	applyConfigBundle,
	CONFIG_BUNDLE_MAX_FILE_BYTES,
	type ConfigBundle,
	type ConfigBundleApplyResult,
	type ConfigBundleImportInput,
	type ConfigBundlePreview,
	previewConfigBundle,
} from "@/lib/config-bundle-api";

export function useBundleImport(projectId: string) {
	const { t } = useTranslation("projects");
	const qc = useQueryClient();
	const [fileName, setFileName] = useState("");
	const [bundleText, setBundleText] = useState("");
	const [bundle, setBundle] = useState<ConfigBundle | null>(null);
	const [fileError, setFileError] = useState<string | null>(null);
	const [roleIds, setRoleIdsState] = useState<string[]>([]);
	const [environmentId, setEnvironmentIdState] = useState("");
	const [handleOverrides, setHandleOverrides] = useState<
		Record<string, string>
	>({});
	const [preview, setPreview] = useState<ConfigBundlePreview | null>(null);
	const [dirty, setDirty] = useState(false);
	const [result, setResult] = useState<ConfigBundleApplyResult | null>(null);

	const previewMutation = useMutation({
		mutationFn: (input: ConfigBundleImportInput) =>
			previewConfigBundle(projectId, input),
		onSuccess: (next) => {
			setPreview(next);
			setDirty(false);
		},
		onError: () => setPreview(null),
	});

	const applyMutation = useMutation({
		mutationFn: (input: ConfigBundleImportInput) =>
			applyConfigBundle(projectId, input),
		onSuccess: (next) => {
			setResult(next);
			invalidateAgentDirectory(projectId);
			qc.invalidateQueries({ queryKey: ["projects", projectId, "agents"] });
			qc.invalidateQueries({
				queryKey: ["projects", projectId, "automations"],
			});
		},
	});

	const busy = previewMutation.isPending || applyMutation.isPending;
	const needsRoles =
		bundle?.resources.some((resource) => resource.kind === "agent") ?? false;
	const needsEnvironment =
		bundle?.resources.some(
			(resource) =>
				resource.kind === "agent" &&
				resource.spec.agent_type === "provider_cli",
		) ?? false;
	const canPreview =
		bundleText !== "" &&
		(!needsRoles || roleIds.length > 0) &&
		(!needsEnvironment || environmentId !== "");

	function reset() {
		setFileName("");
		setBundleText("");
		setBundle(null);
		setFileError(null);
		setRoleIdsState([]);
		setEnvironmentIdState("");
		setHandleOverrides({});
		setPreview(null);
		setDirty(false);
		setResult(null);
		previewMutation.reset();
		applyMutation.reset();
	}

	function markDirty() {
		if (preview) setDirty(true);
	}

	function clearImportState() {
		setBundleText("");
		setBundle(null);
		setFileError(null);
		setPreview(null);
		setDirty(false);
		setHandleOverrides({});
		setResult(null);
		previewMutation.reset();
		applyMutation.reset();
	}

	async function handleFile(file: File | undefined) {
		if (!file) return;
		setFileName(file.name);
		clearImportState();
		if (file.size > CONFIG_BUNDLE_MAX_FILE_BYTES) {
			setFileError(t("agents.configBundle.import.fileTooLarge"));
			return;
		}
		try {
			const text = await file.text();
			const parsed = JSON.parse(text) as Partial<ConfigBundle>;
			if (
				!parsed ||
				typeof parsed !== "object" ||
				!Array.isArray(parsed.resources)
			) {
				throw new Error("invalid bundle");
			}
			setBundleText(text);
			setBundle(parsed as ConfigBundle);
		} catch {
			setFileError(t("agents.configBundle.import.invalidFile"));
		}
	}

	function setRoleIds(ids: string[]) {
		setRoleIdsState(ids);
		markDirty();
	}

	function setEnvironmentId(id: string) {
		setEnvironmentIdState(id);
		markDirty();
	}

	function changeHandleOverride(handle: string, value: string) {
		setHandleOverrides((prev) => {
			const next = { ...prev };
			if (value.trim() === "") delete next[handle];
			else next[handle] = value;
			return next;
		});
		markDirty();
	}

	function buildInput(): ConfigBundleImportInput {
		const overrides = Object.fromEntries(
			Object.entries(handleOverrides)
				.map(([key, value]) => [key, value.trim()] as const)
				.filter(([, value]) => value !== ""),
		);
		return {
			bundle: bundleText,
			...(Object.keys(overrides).length > 0
				? { handle_overrides: overrides }
				: {}),
			role_ids: roleIds,
			...(environmentId ? { default_environment_id: environmentId } : {}),
		};
	}

	function runPreview() {
		previewMutation.mutate(buildInput());
	}

	function runApply() {
		applyMutation.mutate(buildInput());
	}

	const previewError = previewMutation.isError
		? (getApiErrorMessage(previewMutation.error) ??
			t("agents.configBundle.import.previewFailed"))
		: null;
	const applyError = applyMutation.isError
		? (getApiErrorMessage(applyMutation.error) ??
			t("agents.configBundle.import.applyFailed"))
		: null;

	return {
		fileName,
		bundle,
		fileError,
		roleIds,
		environmentId,
		handleOverrides,
		preview,
		dirty,
		result,
		busy,
		needsRoles,
		needsEnvironment,
		canPreview,
		previewError,
		applyError,
		previewPending: previewMutation.isPending,
		applyPending: applyMutation.isPending,
		reset,
		handleFile,
		setRoleIds,
		setEnvironmentId,
		changeHandleOverride,
		runPreview,
		runApply,
	};
}
