import { useMutation, useQuery } from "@tanstack/react-query";
import { useState } from "react";
import { useTranslation } from "react-i18next";
import { Alert, AlertDescription } from "@/components/ui/alert";
import { Button } from "@/components/ui/button";
import {
	Card,
	CardContent,
	CardDescription,
	CardFooter,
	CardHeader,
	CardTitle,
} from "@/components/ui/card";
import { Skeleton } from "@/components/ui/skeleton";
import {
	decideConsent,
	getConsent,
	isAgentRequest,
	isHttpUrl,
} from "@/lib/oauth-api";

// Scopes the server can grant; anything else is shown as the raw name.
const SCOPE_LABEL_KEYS = {
	mcp: "oauthConsent.scopes.mcp",
	offline_access: "oauthConsent.scopes.offline_access",
	agent: "oauthConsent.scopes.agent",
} as const;

function ErrorAlert({ message }: { message: string }) {
	return (
		<Alert variant="destructive">
			<AlertDescription>{message}</AlertDescription>
		</Alert>
	);
}

/** Why an agent sign-in could not be shown, by the API's answer. */
function agentErrorKey(error: unknown) {
	const status = (error as { response?: { status?: number } } | null)?.response
		?.status;
	if (status === 403) return "oauthConsent.errors.agentForbidden" as const;
	if (status === 404) return "oauthConsent.errors.agentNotFound" as const;
	return "oauthConsent.errors.invalidRequest" as const;
}

/**
 * Asks the signed-in user to approve or deny an OAuth client: a remote MCP
 * client such as Claude, the paca CLI, or `paca agent login` asking to run as
 * one agent. `search` is the query string `/oauth/authorize`
 * forwarded here. Server error text is never shown, only fixed messages.
 */
export function ConsentPage({ search }: { search: string }) {
	const { t } = useTranslation("auth");
	const [decisionError, setDecisionError] = useState<string | null>(null);
	const hasQuery = search.replace(/^\?/, "") !== "";

	const info = useQuery({
		queryKey: ["oauth-consent", search],
		queryFn: () => getConsent(search),
		enabled: hasQuery,
		retry: false,
		staleTime: Number.POSITIVE_INFINITY,
	});

	const decide = useMutation({
		mutationFn: (approve: boolean) => decideConsent(search, approve),
		onSuccess: (redirectTo) => {
			// The API builds this URL, but never hand the browser anything but a
			// web address.
			if (!isHttpUrl(redirectTo)) {
				setDecisionError(t("oauthConsent.errors.badRedirect"));
				return;
			}
			window.location.assign(redirectTo);
		},
		onError: () => setDecisionError(t("oauthConsent.errors.decisionFailed")),
	});
	// Stay disabled once the browser is on its way, so a second click can't
	// ask for another code.
	const busy = decide.isPending || (decide.isSuccess && !decisionError);

	const forAgent = isAgentRequest(search);

	let body: React.ReactNode;
	if (hasQuery && info.isError && forAgent) {
		// The app is still waiting for an answer: let the user send one.
		body = (
			<>
				<CardContent className="space-y-4">
					<ErrorAlert message={t(agentErrorKey(info.error))} />
					{decisionError && <ErrorAlert message={decisionError} />}
				</CardContent>
				<CardFooter className="justify-end">
					<Button
						variant="outline"
						disabled={busy}
						onClick={() => {
							setDecisionError(null);
							decide.mutate(false);
						}}
					>
						{t("oauthConsent.deny")}
					</Button>
				</CardFooter>
			</>
		);
	} else if (!hasQuery || info.isError) {
		body = <ErrorAlert message={t("oauthConsent.errors.invalidRequest")} />;
	} else if (!info.data) {
		body = (
			<div
				role="status"
				aria-busy="true"
				aria-label={t("oauthConsent.loading")}
			>
				<Skeleton className="h-24 w-full" />
			</div>
		);
	} else {
		const { clientName, redirectHost, loopbackOnly, scopes, agent } = info.data;
		const names = {
			client: clientName,
			agent: agent?.name ?? "",
			handle: agent?.handle ?? "",
		};
		body = (
			<>
				<CardHeader>
					<CardTitle>
						<h1>
							{agent
								? t("oauthConsent.agentTitle", names)
								: t("oauthConsent.title", names)}
						</h1>
					</CardTitle>
					<CardDescription>
						{agent
							? t("oauthConsent.agentDescription", names)
							: t("oauthConsent.description", names)}
					</CardDescription>
				</CardHeader>
				<CardContent className="space-y-4">
					<section aria-labelledby="oauth-scopes">
						<h2 id="oauth-scopes" className="mb-1 text-sm font-medium">
							{t("oauthConsent.scopesTitle")}
						</h2>
						<ul className="list-disc space-y-1 pl-5">
							{scopes.map((scope) => (
								<li key={scope}>
									{scope in SCOPE_LABEL_KEYS
										? t(
												SCOPE_LABEL_KEYS[
													scope as keyof typeof SCOPE_LABEL_KEYS
												],
											)
										: scope}
								</li>
							))}
						</ul>
					</section>
					<section aria-labelledby="oauth-redirect">
						<h2 id="oauth-redirect" className="mb-1 text-sm font-medium">
							{t("oauthConsent.redirectTitle")}
						</h2>
						<p className="font-mono font-bold break-all">{redirectHost}</p>
						{loopbackOnly && (
							<p className="mt-1 text-muted-foreground">
								{t("oauthConsent.loopbackHint")}
							</p>
						)}
					</section>
					{decisionError && <ErrorAlert message={decisionError} />}
				</CardContent>
				<CardFooter className="justify-end gap-2">
					<Button
						variant="outline"
						disabled={busy}
						onClick={() => {
							setDecisionError(null);
							decide.mutate(false);
						}}
					>
						{t("oauthConsent.deny")}
					</Button>
					<Button
						disabled={busy}
						onClick={() => {
							setDecisionError(null);
							decide.mutate(true);
						}}
					>
						{t("oauthConsent.approve")}
					</Button>
				</CardFooter>
			</>
		);
	}

	return (
		<div className="flex flex-1 items-center justify-center p-4">
			<Card className="w-full max-w-md">{body}</Card>
		</div>
	);
}
