import { infiniteQueryOptions, queryOptions } from "@tanstack/react-query";
import { apiClient } from "./api-client";
import type { SuccessEnvelope } from "./api-error";
import type { Task } from "./interaction-api";

export const INITIATIVE_STATUSES = [
	"proposed",
	"active",
	"paused",
	"completed",
	"canceled",
] as const;

export type InitiativeStatus = (typeof INITIATIVE_STATUSES)[number];

export interface InitiativeMetric {
	name: string | null;
	unit: string | null;
	baseline: number | null;
	target: number | null;
	current: number | null;
	updated_at: string | null;
	/** (current - baseline) / (target - baseline); can be below 0 or above 1. */
	progress: number | null;
}

export interface InitiativeProjectWork {
	project_id: string;
	name: string;
	task_id_prefix: string;
	total: number;
	done: number;
}

export interface InitiativeWork {
	total: number;
	done: number;
	/** Some linked work is in projects, or on tasks, the caller cannot read. */
	partial: boolean;
	projects: InitiativeProjectWork[];
}

export interface Initiative {
	id: string;
	title: string;
	description?: unknown[] | null;
	status: InitiativeStatus;
	importance: number;
	owner_id: string | null;
	owner: { id: string; name: string } | null;
	/** Calendar days, "YYYY-MM-DD". */
	start_date: string | null;
	target_date: string | null;
	metric: InitiativeMetric;
	work: InitiativeWork;
	created_at: string;
	updated_at: string;
}

export interface InitiativeTask extends Task {
	key: string;
	/** Done and total leaf tasks under this one (itself when it has none). */
	progress: { total: number; done: number };
}

export interface TaskInitiative {
	id: string;
	title: string;
	inherited: boolean;
}

export interface InitiativePayload {
	title?: string;
	description?: unknown[] | null;
	status?: InitiativeStatus;
	importance?: number;
	owner_id?: string | null;
	start_date?: string | null;
	target_date?: string | null;
	metric?: Partial<
		Pick<InitiativeMetric, "name" | "unit" | "baseline" | "target" | "current">
	> | null;
}

interface CursorPage<T> {
	items: T[];
	next_cursor?: string;
	has_more: boolean;
}

export interface InitiativeFilters {
	status?: InitiativeStatus;
	ownerId?: string;
}

export const initiativesKey = ["initiatives"] as const;

const PAGE_SIZE = 50;

export const taskInitiativesQueryOptions = (
	projectId: string,
	taskId: string,
) =>
	queryOptions({
		queryKey: [...initiativesKey, "for-task", projectId, taskId],
		queryFn: async ({ signal }) => {
			const { data } = await apiClient.instance.get<
				SuccessEnvelope<{ items: TaskInitiative[] }>
			>(`/projects/${projectId}/tasks/${taskId}/initiatives`, { signal });
			return data.data.items;
		},
		staleTime: 0,
		refetchOnWindowFocus: true,
		retry: false,
	});

export const initiativesInfiniteQueryOptions = (
	filters: InitiativeFilters = {},
) =>
	infiniteQueryOptions({
		queryKey: [...initiativesKey, "list", filters],
		queryFn: async ({ pageParam }: { pageParam: string | undefined }) => {
			const { data } = await apiClient.instance.get<
				SuccessEnvelope<CursorPage<Initiative>>
			>("/initiatives", {
				params: {
					page_size: PAGE_SIZE,
					status: filters.status,
					owner_id: filters.ownerId,
					cursor: pageParam,
				},
			});
			return data.data;
		},
		initialPageParam: undefined as string | undefined,
		getNextPageParam: (last) => last.next_cursor ?? undefined,
		// There are no live updates: work changes in the projects.
		refetchOnWindowFocus: true,
	});

export const initiativeQueryOptions = (id: string) =>
	queryOptions({
		queryKey: [...initiativesKey, id],
		queryFn: async () => {
			const { data } = await apiClient.instance.get<
				SuccessEnvelope<Initiative>
			>(`/initiatives/${id}`);
			return data.data;
		},
		refetchOnWindowFocus: true,
	});

export const initiativeTasksInfiniteQueryOptions = (id: string) =>
	infiniteQueryOptions({
		queryKey: [...initiativesKey, id, "tasks"],
		queryFn: async ({ pageParam }: { pageParam: string | undefined }) => {
			const { data } = await apiClient.instance.get<
				SuccessEnvelope<CursorPage<InitiativeTask>>
			>(`/initiatives/${id}/tasks`, {
				params: { page_size: 100, cursor: pageParam },
			});
			return data.data;
		},
		initialPageParam: undefined as string | undefined,
		getNextPageParam: (last) => last.next_cursor ?? undefined,
		refetchOnWindowFocus: true,
	});

export async function createInitiative(payload: InitiativePayload) {
	const { data } = await apiClient.instance.post<SuccessEnvelope<Initiative>>(
		"/initiatives",
		payload,
	);
	return data.data;
}

export async function updateInitiative(id: string, payload: InitiativePayload) {
	const { data } = await apiClient.instance.patch<SuccessEnvelope<Initiative>>(
		`/initiatives/${id}`,
		payload,
	);
	return data.data;
}

export async function deleteInitiative(id: string) {
	await apiClient.instance.delete(`/initiatives/${id}`);
}

export async function removeInitiativeProject(id: string, projectId: string) {
	await apiClient.instance.delete(`/initiatives/${id}/projects/${projectId}`);
}

export async function addInitiativeTask(
	id: string,
	projectId: string,
	taskId: string,
) {
	await apiClient.instance.put(
		`/initiatives/${id}/projects/${projectId}/tasks/${taskId}`,
	);
}

export async function removeInitiativeTask(id: string, taskId: string) {
	await apiClient.instance.delete(`/initiatives/${id}/tasks/${taskId}`);
}
