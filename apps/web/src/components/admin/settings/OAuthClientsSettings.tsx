import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { Plus, RotateCcw, X } from "lucide-react";
import { useState } from "react";
import { useTranslation } from "react-i18next";
import { Button } from "@/components/ui/button";
import { Input } from "@/components/ui/input";
import { Spinner } from "@/components/ui/spinner";
import { getApiErrorMessage } from "@/lib/api-error";
import {
	type OAuthRedirectAllowlistResponse,
	oauthRedirectAllowlistQueryOptions,
	resetOAuthRedirectAllowlist,
	updateOAuthRedirectAllowlist,
} from "@/lib/settings-api";

/** Admin card for the remote MCP OAuth redirect URI allowlist. */
export function OAuthClientsSettings() {
	const { t } = useTranslation("admin");
	const query = useQuery(oauthRedirectAllowlistQueryOptions);

	if (query.isError) {
		return (
			<div className="rounded-xl border border-border/60 bg-card p-6">
				<p className="text-sm text-destructive">
					{t("settings.oauth.errors.loadFailed")}
				</p>
				<Button
					size="sm"
					variant="outline"
					className="mt-3"
					onClick={() => query.refetch()}
				>
					{t("settings.oauth.retry")}
				</Button>
			</div>
		);
	}
	if (!query.data) {
		return (
			<div className="flex justify-center rounded-xl border border-border/60 bg-card p-6">
				<Spinner aria-label={t("settings.oauth.loading")} />
			</div>
		);
	}
	const data = query.data;
	return <OAuthAllowlistForm initial={data} />;
}

function OAuthAllowlistForm({
	initial,
}: {
	initial: OAuthRedirectAllowlistResponse;
}) {
	const { t } = useTranslation("admin");
	const queryClient = useQueryClient();
	// state mirrors the last server response, entries is the edited draft.
	const [state, setState] = useState(initial);
	const [entries, setEntries] = useState<string[]>(
		initial.redirect_uri_allowlist,
	);
	const [error, setError] = useState<string | null>(null);

	function apply(updated: OAuthRedirectAllowlistResponse) {
		setState(updated);
		setEntries(updated.redirect_uri_allowlist);
		queryClient.setQueryData(
			oauthRedirectAllowlistQueryOptions.queryKey,
			updated,
		);
		setError(null);
	}

	const trimmed = entries.map((e) => e.trim());
	const cleaned = trimmed.filter((e) => e !== "");

	const save = useMutation({
		mutationFn: () => updateOAuthRedirectAllowlist(cleaned),
		onSuccess: apply,
		onError: (error) =>
			setError(
				getApiErrorMessage(error) ?? t("settings.oauth.errors.saveFailed"),
			),
	});

	const reset = useMutation({
		mutationFn: resetOAuthRedirectAllowlist,
		onSuccess: apply,
		onError: (error) =>
			setError(
				getApiErrorMessage(error) ?? t("settings.oauth.errors.resetFailed"),
			),
	});

	const isDirty =
		JSON.stringify(cleaned) !== JSON.stringify(state.redirect_uri_allowlist);

	return (
		<div className="rounded-xl border border-border/60 bg-card p-6">
			<h3 className="font-[Syne] text-base font-semibold mb-1">
				{t("settings.oauth.title")}
			</h3>
			<p className="text-sm text-muted-foreground mb-4">
				{t("settings.oauth.description")}
			</p>
			{state.defaults_from_environment ? (
				<p className="mb-4 rounded-lg bg-muted/60 px-3 py-2 text-xs text-muted-foreground">
					{t("settings.oauth.defaultHint")}
				</p>
			) : null}

			<p className="text-sm font-medium mb-2">
				{t("settings.oauth.entryLabel")}
			</p>
			<div className="space-y-2">
				{entries.map((entry, index) => (
					// biome-ignore lint/suspicious/noArrayIndexKey: entries are editable rows with no stable id.
					<div key={index} className="flex items-center gap-2">
						<Input
							value={entry}
							onChange={(e) =>
								setEntries(
									entries.map((v, i) => (i === index ? e.target.value : v)),
								)
							}
							placeholder={t("settings.oauth.entryPlaceholder")}
							aria-label={t("settings.oauth.entryLabel")}
						/>
						<Button
							type="button"
							variant="ghost"
							size="icon"
							aria-label={t("settings.oauth.remove")}
							onClick={() => setEntries(entries.filter((_, i) => i !== index))}
						>
							<X className="size-4" />
						</Button>
					</div>
				))}
			</div>
			{entries.length === 0 ? (
				<p className="mb-2 text-xs text-muted-foreground">
					{t("settings.oauth.emptyHint")}
				</p>
			) : null}
			<Button
				type="button"
				variant="outline"
				size="sm"
				className="mt-2 gap-1.5"
				onClick={() => setEntries([...entries, ""])}
			>
				<Plus className="size-3.5" />
				{t("settings.oauth.addEntry")}
			</Button>

			{error ? (
				<p className="mt-3 text-xs text-destructive bg-destructive/10 rounded-lg px-3 py-2">
					{error}
				</p>
			) : null}

			<div className="mt-4 flex items-center gap-2">
				<Button
					size="sm"
					disabled={!isDirty || save.isPending}
					onClick={() => save.mutate()}
					className="gap-1.5"
				>
					{save.isPending ? (
						<Spinner aria-hidden="true" className="size-3.5" />
					) : null}
					{t("settings.oauth.save")}
				</Button>
				<Button
					size="sm"
					variant="outline"
					className="gap-1.5"
					disabled={state.defaults_from_environment || reset.isPending}
					onClick={() => reset.mutate()}
				>
					<RotateCcw className="size-3.5" />
					{t("settings.oauth.reset")}
				</Button>
			</div>
			<p className="mt-2 text-xs text-muted-foreground">
				{t("settings.oauth.resetHint")}
			</p>
		</div>
	);
}
