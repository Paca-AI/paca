import { useInfiniteQuery } from "@tanstack/react-query";
import { useEffect } from "react";
import { useTranslation } from "react-i18next";
import { OptionSelect } from "@/components/ui/option-select";
import { projectsLookupInfiniteQueryOptions } from "@/lib/project-api";

/** Picks one of the projects the caller can access. */
export function ProjectSelect({
	value,
	onChange,
	label,
}: {
	value: string;
	onChange: (projectId: string) => void;
	label: string;
}) {
	const { t } = useTranslation("initiatives");
	const { data, hasNextPage, isFetchingNextPage, isError, fetchNextPage } =
		useInfiniteQuery(projectsLookupInfiniteQueryOptions());
	useEffect(() => {
		if (hasNextPage && !isFetchingNextPage && !isError) void fetchNextPage();
	}, [hasNextPage, isFetchingNextPage, isError, fetchNextPage]);
	const projects = (data?.pages.flatMap((p) => p.items) ?? []).sort((a, b) =>
		a.name.localeCompare(b.name),
	);

	return (
		<OptionSelect
			aria-label={label}
			value={value}
			onValueChange={onChange}
			options={[
				{ value: "", label: t("work.chooseProject") },
				...projects.map((p) => ({ value: p.id, label: p.name })),
			]}
		/>
	);
}
