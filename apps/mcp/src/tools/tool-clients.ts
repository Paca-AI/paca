import type {
	PacaAPIAgentClient,
	PacaAPIAnnotationClient,
	PacaAPIAutomationClient,
	PacaAPIClient,
	PacaAPIConfigBundleClient,
	PacaAPIConversationClient,
	PacaAPIDocClient,
	PacaAPIExtendedClient,
	PacaAPITaskExtendedClient,
	PacaAPIViewsClient,
} from "../api/index.js";

/** Every API client a core tool handler may need, built once per server. */
export interface ToolClients {
	apiClient: PacaAPIClient;
	extendedClient: PacaAPIExtendedClient;
	viewsClient: PacaAPIViewsClient;
	taskExtendedClient: PacaAPITaskExtendedClient;
	docClient: PacaAPIDocClient;
	automationClient: PacaAPIAutomationClient;
	conversationClient: PacaAPIConversationClient;
	annotationClient: PacaAPIAnnotationClient;
	agentClient: PacaAPIAgentClient;
	configBundleClient: PacaAPIConfigBundleClient;
}
