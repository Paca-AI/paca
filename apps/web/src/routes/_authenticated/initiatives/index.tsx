import { createFileRoute } from "@tanstack/react-router";
import {
	InitiativeListPage,
	parseInitiativeListSearch,
} from "@/components/initiatives/initiative-list-page";

export const Route = createFileRoute("/_authenticated/initiatives/")({
	validateSearch: parseInitiativeListSearch,
	component: InitiativesRoute,
});

function InitiativesRoute() {
	const search = Route.useSearch();
	return <InitiativeListPage search={search} />;
}
