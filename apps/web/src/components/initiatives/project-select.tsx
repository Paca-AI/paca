import { useInfiniteQuery } from "@tanstack/react-query";
import { useEffect } from "react";
import { useTranslation } from "react-i18next";
import {
	NativeSelect,
	NativeSelectOption,
} from "@/components/ui/native-select";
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
		<NativeSelect
			aria-label={label}
			value={value}
			onChange={(e) => onChange(e.target.value)}
		>
			<NativeSelectOption value="">
				{t("work.chooseProject")}
			</NativeSelectOption>
			{projects.map((p) => (
				<NativeSelectOption key={p.id} value={p.id}>
					{p.name}
				</NativeSelectOption>
			))}
		</NativeSelect>
	);
}
