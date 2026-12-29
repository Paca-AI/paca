import { useMutation, useQueryClient } from "@tanstack/react-query";
import { AlertCircle, ArrowLeft, ArrowRight, ExternalLink } from "lucide-react";
import { type FormEvent, useState } from "react";
import { useTranslation } from "react-i18next";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Input } from "@/components/ui/input";
import { Label } from "@/components/ui/label";
import { Spinner } from "@/components/ui/spinner";
import { usePermissions } from "@/hooks/use-permissions";
import {
	type JiraPreview,
	type ProjectImport,
	previewJiraImport,
	startJiraImport,
} from "@/lib/import-api";
import { cn } from "@/lib/utils";
import {
	type ChosenUser,
	cleanPrefix,
	initialChoices,
	peopleMap,
	stepForError,
	WIZARD_STEPS,
	type WizardError,
	type WizardStep,
	wizardError,
} from "./jira-import-state";
import { PacaUserPicker } from "./paca-user-picker";

const API_TOKEN_URL =
	"https://id.atlassian.com/manage-profile/security/api-tokens";

/**
 * Collects what a Jira import needs in three steps — the connection and
 * project key, the new project's name and prefix, and who each Jira person
 * is — then starts it. `onStarted` gets the queued import.
 */
export function JiraImportWizard({
	onStarted,
}: {
	onStarted: (imp: ProjectImport) => void;
}) {
	const { t } = useTranslation("projects");
	const queryClient = useQueryClient();
	const { hasPermission } = usePermissions();
	const canListUsers = hasPermission("users:read");

	const [step, setStep] = useState<WizardStep>("connect");
	const [site, setSite] = useState("");
	const [email, setEmail] = useState("");
	const [token, setToken] = useState("");
	const [projectKey, setProjectKey] = useState("");
	const [preview, setPreview] = useState<JiraPreview | null>(null);
	const [name, setName] = useState("");
	const [prefix, setPrefix] = useState("");
	const [choices, setChoices] = useState<Record<string, ChosenUser>>({});
	const [error, setError] = useState<WizardError | null>(null);

	const connection = {
		site: site.trim(),
		email: email.trim(),
		api_token: token.trim(),
	};

	const previewMutation = useMutation({
		mutationFn: () =>
			previewJiraImport({
				...connection,
				project_key: projectKey.trim().toUpperCase(),
			}),
		onSuccess: (p) => {
			setError(null);
			// A different project starts over; the same one keeps what was typed.
			if (!preview || preview.key !== p.key || preview.site !== p.site) {
				setName(p.name);
				setPrefix(p.suggested_prefix);
				setChoices(initialChoices(p.people));
			}
			setPreview(p);
			setStep("review");
		},
		onError: (err) => setError(wizardError(err)),
	});

	const startMutation = useMutation({
		mutationFn: (p: JiraPreview) =>
			startJiraImport({
				...connection,
				project_key: p.key,
				name: name.trim(),
				task_id_prefix: prefix,
				people: peopleMap(p.people, choices),
			}),
		onSuccess: async (imp) => {
			await queryClient.invalidateQueries({ queryKey: ["projects"] });
			onStarted(imp);
		},
		onError: (err) => {
			const e = wizardError(err);
			setError(e);
			setStep(stepForError(e));
		},
	});

	const connectReady =
		connection.site !== "" &&
		connection.email !== "" &&
		connection.api_token !== "" &&
		projectKey.trim() !== "";

	const submitConnect = (e: FormEvent) => {
		e.preventDefault();
		if (connectReady && !previewMutation.isPending) previewMutation.mutate();
	};

	const fieldError = (field: WizardError["field"]) =>
		error?.field === field ? t(`import.errors.${error.key}`) : null;

	return (
		<div className="space-y-6">
			<StepIndicator step={step} />

			{step === "connect" ? (
				<form className="space-y-4" onSubmit={submitConnect}>
					<div className="space-y-1.5">
						<Label htmlFor="jira-site">{t("import.connect.siteLabel")}</Label>
						<Input
							id="jira-site"
							value={site}
							onChange={(e) => setSite(e.target.value)}
							placeholder={t("import.connect.sitePlaceholder")}
							autoComplete="url"
							autoFocus
						/>
					</div>
					<div className="space-y-1.5">
						<Label htmlFor="jira-email">{t("import.connect.emailLabel")}</Label>
						<Input
							id="jira-email"
							type="email"
							value={email}
							onChange={(e) => setEmail(e.target.value)}
							placeholder={t("import.connect.emailPlaceholder")}
							autoComplete="email"
						/>
					</div>
					<div className="space-y-1.5">
						<Label htmlFor="jira-token">{t("import.connect.tokenLabel")}</Label>
						<Input
							id="jira-token"
							type="password"
							value={token}
							onChange={(e) => setToken(e.target.value)}
							autoComplete="off"
						/>
						<p className="text-xs text-muted-foreground">
							{t("import.connect.tokenHelp")}{" "}
							<a
								href={API_TOKEN_URL}
								target="_blank"
								rel="noopener noreferrer"
								className="inline-flex items-center gap-0.5 font-medium text-primary hover:underline"
							>
								{t("import.connect.tokenLink")}
								<ExternalLink className="size-3" />
							</a>
						</p>
					</div>
					<div className="space-y-1.5">
						<Label htmlFor="jira-key">{t("import.connect.keyLabel")}</Label>
						<Input
							id="jira-key"
							value={projectKey}
							onChange={(e) =>
								setProjectKey(
									e.target.value.toUpperCase().replace(/[^A-Z0-9_]/g, ""),
								)
							}
							placeholder={t("import.connect.keyPlaceholder")}
							className="w-40 font-[JetBrains_Mono,monospace] uppercase"
						/>
						<p className="text-xs text-muted-foreground">
							{t("import.connect.keyHelp")}
						</p>
					</div>
					<p className="text-xs text-muted-foreground">
						{t("import.connect.cloudOnly")}
					</p>
					<ErrorLine message={fieldError("connection")} />
					<div className="flex justify-end">
						<Button
							type="submit"
							size="sm"
							disabled={!connectReady || previewMutation.isPending}
							className="gap-1.5"
						>
							{previewMutation.isPending ? (
								<Spinner aria-hidden="true" className="size-3.5" />
							) : (
								<ArrowRight className="size-3.5" />
							)}
							{t("import.connect.continue")}
						</Button>
					</div>
				</form>
			) : null}

			{step === "review" && preview ? (
				<form
					className="space-y-5"
					onSubmit={(e) => {
						e.preventDefault();
						if (name.trim() && prefix) {
							setError(null);
							setStep("people");
						}
					}}
				>
					<div className="rounded-xl border border-border/60 bg-muted/20 p-4">
						<p className="text-sm font-semibold">
							{preview.name}{" "}
							<span className="font-[JetBrains_Mono,monospace] text-xs font-normal text-muted-foreground">
								{preview.key} · {preview.site}
							</span>
						</p>
						{preview.description ? (
							<p className="mt-1 line-clamp-2 text-xs text-muted-foreground">
								{preview.description}
							</p>
						) : null}
						<NameList
							label={t("import.review.issueTypes")}
							names={preview.issue_types}
						/>
						<NameList
							label={t("import.review.statuses")}
							names={preview.statuses}
						/>
						<p className="mt-3 text-xs text-muted-foreground">
							{t("import.review.mapping")}
						</p>
					</div>
					<div className="space-y-1.5">
						<Label htmlFor="import-name">{t("import.review.nameLabel")}</Label>
						<Input
							id="import-name"
							value={name}
							onChange={(e) => {
								setName(e.target.value);
								if (error?.field === "name") setError(null);
							}}
							aria-invalid={error?.field === "name"}
						/>
						<ErrorLine message={fieldError("name")} />
					</div>
					<div className="space-y-1.5">
						<Label htmlFor="import-prefix">
							{t("import.review.prefixLabel")}
						</Label>
						<Input
							id="import-prefix"
							value={prefix}
							onChange={(e) => {
								setPrefix(cleanPrefix(e.target.value));
								if (error?.field === "prefix") setError(null);
							}}
							maxLength={10}
							aria-invalid={error?.field === "prefix"}
							className="w-32 font-[JetBrains_Mono,monospace] uppercase"
						/>
						<p className="text-xs text-muted-foreground">
							{t("import.review.prefixHelp", {
								example: `${prefix || preview.suggested_prefix}-12`,
							})}
						</p>
						<ErrorLine message={fieldError("prefix")} />
					</div>
					<ErrorLine message={fieldError("connection")} />
					<div className="flex justify-between">
						<Button
							type="button"
							variant="outline"
							size="sm"
							className="gap-1.5"
							onClick={() => {
								setError(null);
								setStep("connect");
							}}
						>
							<ArrowLeft className="size-3.5" />
							{t("import.back")}
						</Button>
						<Button
							type="submit"
							size="sm"
							className="gap-1.5"
							disabled={!name.trim() || !prefix}
						>
							<ArrowRight className="size-3.5" />
							{t("import.review.continue")}
						</Button>
					</div>
				</form>
			) : null}

			{step === "people" && preview ? (
				<div className="space-y-4">
					<p className="text-sm text-muted-foreground">
						{t("import.people.description")}
					</p>
					<PeopleList
						preview={preview}
						choices={choices}
						onChoose={(accountId, user) =>
							setChoices((c) => {
								const next = { ...c };
								if (user) next[accountId] = user;
								else delete next[accountId];
								return next;
							})
						}
						canChoose={canListUsers}
					/>
					<p className="text-xs text-muted-foreground">
						{t("import.people.unmatchedHint")}
					</p>
					<ErrorLine message={error ? t(`import.errors.${error.key}`) : null} />
					<div className="flex justify-between">
						<Button
							type="button"
							variant="outline"
							size="sm"
							className="gap-1.5"
							disabled={startMutation.isPending}
							onClick={() => {
								setError(null);
								setStep("review");
							}}
						>
							<ArrowLeft className="size-3.5" />
							{t("import.back")}
						</Button>
						<Button
							type="button"
							size="sm"
							className="gap-1.5 shadow-sm shadow-primary/20"
							disabled={startMutation.isPending}
							onClick={() => startMutation.mutate(preview)}
						>
							{startMutation.isPending ? (
								<Spinner aria-hidden="true" className="size-3.5" />
							) : (
								<ArrowRight className="size-3.5" />
							)}
							{t("import.people.start")}
						</Button>
					</div>
				</div>
			) : null}
		</div>
	);
}

function StepIndicator({ step }: { step: WizardStep }) {
	const { t } = useTranslation("projects");
	const current = WIZARD_STEPS.indexOf(step);
	return (
		<ol className="flex items-center gap-2 text-xs">
			{WIZARD_STEPS.map((s, i) => (
				<li key={s} className="flex items-center gap-2">
					<span
						aria-current={i === current ? "step" : undefined}
						className={cn(
							"flex items-center gap-1.5 rounded-full px-2.5 py-1",
							i === current
								? "bg-primary/10 font-semibold text-primary"
								: i < current
									? "text-foreground"
									: "text-muted-foreground",
						)}
					>
						<span className="tabular-nums">{i + 1}</span>
						{t(`import.steps.${s}`)}
					</span>
					{i < WIZARD_STEPS.length - 1 ? (
						<span className="h-px w-4 bg-border" aria-hidden="true" />
					) : null}
				</li>
			))}
		</ol>
	);
}

function NameList({ label, names }: { label: string; names: string[] }) {
	if (names.length === 0) return null;
	return (
		<div className="mt-3">
			<p className="mb-1 text-[11px] font-medium uppercase tracking-wide text-muted-foreground">
				{label}
			</p>
			<div className="flex flex-wrap gap-1">
				{names.map((n) => (
					<Badge key={n} variant="secondary" className="font-normal">
						{n}
					</Badge>
				))}
			</div>
		</div>
	);
}

function PeopleList({
	preview,
	choices,
	onChoose,
	canChoose,
}: {
	preview: JiraPreview;
	choices: Record<string, ChosenUser>;
	onChoose: (accountId: string, user: ChosenUser | null) => void;
	canChoose: boolean;
}) {
	const { t } = useTranslation("projects");
	const people = preview.people;
	const matched = people.filter((p) => choices[p.account_id]).length;

	return (
		<div className="space-y-2">
			{preview.people_unavailable ? (
				<Notice>{t("import.people.unavailable")}</Notice>
			) : people.length === 0 ? (
				<Notice>{t("import.people.empty")}</Notice>
			) : null}
			{preview.people_truncated ? (
				<Notice>
					{t("import.people.truncated", { count: people.length })}
				</Notice>
			) : null}
			{!canChoose && people.length > 0 ? (
				<Notice>{t("import.people.noPermissionToChoose")}</Notice>
			) : null}
			{people.length > 0 ? (
				<>
					<p className="text-xs font-medium text-muted-foreground">
						{t("import.people.summary", { matched, total: people.length })}
					</p>
					<ul className="divide-y divide-border/50 rounded-xl border border-border/60">
						{people.map((p) => {
							const chosen = choices[p.account_id] ?? null;
							const byEmail = !!p.user_id && chosen?.id === p.user_id;
							return (
								<li
									key={p.account_id}
									className="grid grid-cols-1 items-center gap-2 px-3 py-2 sm:grid-cols-2"
								>
									<div className="min-w-0">
										<p className="truncate text-sm font-medium">{p.name}</p>
										<p className="truncate text-xs text-muted-foreground">
											{p.email || t("import.people.emailHidden")}
										</p>
									</div>
									<div className="min-w-0">
										{canChoose ? (
											<PacaUserPicker
												label={p.name}
												value={chosen}
												onChange={(u) =>
													// Clearing an email match falls back to it: the
													// import would match by email again.
													onChoose(
														p.account_id,
														u ??
															(p.user_id
																? { id: p.user_id, name: p.user_name ?? "" }
																: null),
													)
												}
												allowNone={!p.user_id}
											/>
										) : (
											<p
												className={cn(
													"text-sm",
													!chosen && "text-muted-foreground",
												)}
											>
												{chosen ? chosen.name : t("import.people.notMatched")}
											</p>
										)}
										{byEmail ? (
											<p className="mt-0.5 text-[11px] text-muted-foreground">
												{t("import.people.matchedByEmail")}
											</p>
										) : null}
									</div>
								</li>
							);
						})}
					</ul>
				</>
			) : null}
		</div>
	);
}

function Notice({ children }: { children: React.ReactNode }) {
	return (
		<p className="rounded-lg bg-muted/40 px-3 py-2 text-xs text-muted-foreground">
			{children}
		</p>
	);
}

function ErrorLine({ message }: { message: string | null }) {
	if (!message) return null;
	return (
		<p
			role="alert"
			className="flex items-start gap-1.5 rounded-lg bg-destructive/10 px-3 py-2 text-xs text-destructive"
		>
			<AlertCircle className="mt-px size-3.5 shrink-0" />
			{message}
		</p>
	);
}
