import { createFileRoute, useRouterState } from "@tanstack/react-router";
import { ConsentPage } from "@/components/oauth/consent-page";

// The gateway sends exactly /oauth/consent here (every other /oauth/* path
// is the API's). /oauth/authorize redirects to it with the authorization
// request as the query string, which is read raw and forwarded to the API.
export const Route = createFileRoute("/_authenticated/oauth/consent")({
	component: OAuthConsentRoute,
});

function OAuthConsentRoute() {
	const search = useRouterState({ select: (s) => s.location.searchStr });
	return <ConsentPage search={search} />;
}
