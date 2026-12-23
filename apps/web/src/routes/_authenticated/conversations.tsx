import { createFileRoute } from "@tanstack/react-router";
import { ConversationsLayout } from "@/components/projects/agents/conversations-layout";

// Global sibling of routes/_authenticated/projects/$projectId/conversations —
// same UI (see components/projects/agents/conversations-layout.tsx), reused
// as-is, just with no projectId: lists the caller's own global-chat
// conversations (with global agents, from the home/admin pages) instead of
// one project's.
export const Route = createFileRoute("/_authenticated/conversations")({
	// The list isn't prefetched here, for the same reason as in the project
	// sibling: ConversationsLayout fetches it only with conversations.read, and
	// a 403 in the loader would replace the page with the error boundary
	// instead of showing NoPermissionState.
	component: () => <ConversationsLayout />,
});
