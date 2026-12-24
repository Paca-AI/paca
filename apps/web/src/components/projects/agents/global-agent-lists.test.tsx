// Which list of global agents each surface asks for: a global chat picker only
// offers agents the caller may chat with (GET /agents?chattable=true); the
// conversation filter and the project "add member" dialog list all of them.

import { act, renderHook, screen, waitFor } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import type { ReactNode } from "react";
import { beforeEach, describe, expect, it, vi } from "vitest";

const mockGet = vi.hoisted(() => vi.fn());

vi.mock("@/lib/api-client", () => ({
	apiClient: { instance: { get: mockGet } },
	onTokenRefreshed: () => () => {},
}));

import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { useAddMemberCandidates } from "@/components/projects/team/use-add-member-candidates";
import {
	chattableAgentsInfiniteQueryOptions,
	globalAgentsKey,
	globalChatAgentsInfiniteQueryOptions,
} from "@/lib/agent-api";
import { renderWithQueries } from "@/test/render-with-queries";
import { GlobalAIChatFloat } from "../ai-chat-float-global";
import {
	AgentPickerContext,
	AgentPickerInline,
	useGlobalAgentPicker,
} from "./agent-picker";
import { ConversationFilters } from "./conversation-filters";
import { NewConversationThread } from "./new-conversation-thread";

vi.mock("@tanstack/react-router", async () => ({
	...(await vi.importActual<typeof import("@tanstack/react-router")>(
		"@tanstack/react-router",
	)),
	useNavigate: () => vi.fn(),
	useParams: () => ({}),
	Link: ({ children }: { children?: ReactNode }) => <a href="/">{children}</a>,
}));

vi.mock("@/hooks/use-global-agent-realtime", () => ({
	useGlobalAgentRealtime: () => {},
}));

const agent = (id: string, name: string) => ({ id, name, handle: id });
const ALLOWED = agent("a1", "Allowed Bot");
const DENIED = agent("a2", "Denied Bot");

type Params = Record<string, unknown>;

/** The query parameters of every page of GET /agents asked for (not the
 *  directory's lookups by id). */
const listRequests = () =>
	mockGet.mock.calls
		.filter(([url, config]) => url === "/agents" && !config?.params?.ids)
		.map(([, config]) => config.params as Params);

let chattable = [ALLOWED];

beforeEach(() => {
	chattable = [ALLOWED];
	mockGet.mockReset().mockImplementation((url: string, config) => {
		const params: Params = config?.params ?? {};
		const items =
			url !== "/agents" ? [] : params.chattable ? chattable : [ALLOWED, DENIED];
		return Promise.resolve({
			data: {
				success: true,
				data: { items, page_size: 30, next_cursor: null },
			},
		});
	});
});

const CHAT = ["conversations:read", "conversations:write"];

function Picker() {
	const { agentId, pickerState } = useGlobalAgentPicker();
	return (
		<AgentPickerContext.Provider value={pickerState}>
			<AgentPickerInline />
			<output>{agentId}</output>
		</AgentPickerContext.Provider>
	);
}

describe("global chat pickers", () => {
	it.each([
		["the new conversation thread", <NewConversationThread key="new" />],
		["the floating chat", <GlobalAIChatFloat key="float" />],
	])("%s asks only for agents the caller may chat with", async (_name, ui) => {
		renderWithQueries(ui, { permissions: CHAT });
		await waitFor(() => expect(listRequests()).not.toHaveLength(0));
		for (const params of listRequests()) {
			expect(params).toMatchObject({ chattable: "true" });
		}
	});

	it("offers no agent, Auto included, when the caller may chat with none", async () => {
		chattable = [];
		renderWithQueries(<Picker />, { permissions: CHAT });
		expect(
			await screen.findByText("No agents available yet."),
		).toBeInTheDocument();
		expect(screen.queryByRole("button")).not.toBeInTheDocument();
		expect(screen.getByRole("status")).toBeEmptyDOMElement();
	});
});

describe("lists that are not for starting a chat", () => {
	it("the conversation filter lists every global agent", async () => {
		renderWithQueries(
			<ConversationFilters
				projectId={undefined}
				filters={{}}
				onFiltersChange={() => {}}
			/>,
		);
		await userEvent.click(screen.getByRole("button"));
		expect(await screen.findByText("Denied Bot")).toBeInTheDocument();
		for (const params of listRequests()) {
			expect(params).not.toHaveProperty("chattable");
		}
	});

	it("the add member dialog lists every global agent", async () => {
		const client = new QueryClient();
		renderHook(
			() =>
				useAddMemberCandidates({
					open: true,
					mode: "agent",
					projectId: "p1",
					canReadUsers: false,
					canInviteServiceAccounts: false,
				}),
			{
				wrapper: ({ children }) => (
					<QueryClientProvider client={client}>{children}</QueryClientProvider>
				),
			},
		);
		await waitFor(() => expect(listRequests()).toHaveLength(1));
		expect(listRequests()[0]).toEqual({
			page_size: 30,
			allowed_in_project: "p1",
		});
	});
});

describe("the two lists in the cache", () => {
	it("are separate entries, both reached by the invalidations", async () => {
		const client = new QueryClient();
		const all = chattableAgentsInfiniteQueryOptions();
		const chat = globalChatAgentsInfiniteQueryOptions();
		const names = (key: readonly unknown[]) =>
			client
				.getQueryData<{ pages: { items: { name: string }[] }[] }>(key)
				?.pages.flatMap((p) => p.items.map((a) => a.name));

		for (const key of [globalAgentsKey, [...globalAgentsKey, "chattable"]]) {
			await client.fetchInfiniteQuery(all);
			await client.fetchInfiniteQuery(chat);
			expect(names(all.queryKey)).toEqual(["Allowed Bot", "Denied Bot"]);
			expect(names(chat.queryKey)).toEqual(["Allowed Bot"]);

			await act(() => client.invalidateQueries({ queryKey: key }));
			for (const { queryKey } of [all, chat]) {
				expect(client.getQueryState(queryKey)?.isInvalidated).toBe(true);
			}
		}
	});
});
