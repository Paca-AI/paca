import { agentApiErrorCodes } from "./api-error-codes-agent";
import { coreApiErrorCodes } from "./api-error-codes-core";

/**
 * Machine-readable error codes returned by the API in error envelopes.
 * Switch on these values instead of HTTP status codes or message strings,
 * as messages are subject to change.
 */
export const ApiErrorCode = {
	...coreApiErrorCodes,
	...agentApiErrorCodes,
} as const;

export type ApiErrorCode = (typeof ApiErrorCode)[keyof typeof ApiErrorCode];
