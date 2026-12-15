import type { TFunction } from "i18next";
import { ApiErrorCode } from "./api-error-codes";

export { ApiErrorCode } from "./api-error-codes";

/** Returns true when an Axios error is a 403 AUTH_PASSWORD_CHANGE_REQUIRED. */
export function isPasswordChangeRequired(err: unknown): boolean {
	const e = err as {
		response?: { status?: number; data?: { error_code?: string } };
	};
	return (
		e?.response?.status === 403 &&
		e?.response?.data?.error_code === ApiErrorCode.PasswordChangeRequired
	);
}

/** The HTTP status code of an Axios error's response, or undefined for a
 *  non-HTTP failure (network error, timeout) or a non-Axios error. */
export function getHttpStatus(error: unknown): number | undefined {
	return (error as { response?: { status?: number } } | undefined)?.response
		?.status;
}

/**
 * True for a plain "you don't have permission" 403 — every 403 except the
 * one that means something more specific and is already handled elsewhere
 * (AUTH_PASSWORD_CHANGE_REQUIRED triggers its own redirect to
 * /change-password in api-client.ts's response interceptor, so a component
 * reacting to it as a normal permission error would show a confusing
 * message for the instant before that redirect lands). Use this to decide
 * whether to render a NoPermissionState instead of a generic error state —
 * see that component's doc comment.
 */
export function isForbiddenError(error: unknown): boolean {
	return getHttpStatus(error) === 403 && !isPasswordChangeRequired(error);
}

/**
 * Returns true when an Axios error is a 404 TASK_NOT_FOUND — i.e. the API has
 * authoritatively confirmed the task doesn't exist, as opposed to a network
 * failure, timeout, or 5xx that says nothing about whether the task exists.
 */
export function isTaskNotFoundError(err: unknown): boolean {
	return getApiErrorCode(err) === ApiErrorCode.TaskNotFound;
}

/** Shape of the success envelope returned by the API on success. */
export interface SuccessEnvelope<T> {
	success: true;
	data: T;
	request_id?: string;
}

/** Shape of the error envelope returned by the API on failure. */
export interface ApiErrorEnvelope {
	success: false;
	error_code: ApiErrorCode;
	error: string;
	/**
	 * Structured, non-localized values for the handful of error codes that
	 * need them (e.g. `PLUGIN_INCOMPATIBLE_HOST_VERSION` carries
	 * `required_version`/`host_version`) — see `getApiErrorDetails`.
	 */
	error_details?: Record<string, string>;
	request_id?: string;
}

/** Discriminated union of all possible API response envelopes. */
export type ApiEnvelope<T> = SuccessEnvelope<T> | ApiErrorEnvelope;

/**
 * Extracts the `error_code` from an Axios error response.
 * Returns `null` when the error is not an API error envelope.
 */
export function getApiErrorCode(error: unknown): ApiErrorCode | null {
	const err = error as {
		response?: { data?: { error_code?: string } };
	};
	const code = err?.response?.data?.error_code;
	if (!code) return null;
	const known = Object.values(ApiErrorCode) as string[];
	return known.includes(code) ? (code as ApiErrorCode) : null;
}

/**
 * Extracts the human-readable `error` message from an API error envelope.
 * This is free-text set by the server and is never localized — prefer
 * `getApiErrorDetails` plus a translated string with interpolation when the
 * code supports it, and fall back to this only for unrecognized codes.
 * Returns `null` when the error is not an API error envelope.
 */
export function getApiErrorMessage(error: unknown): string | null {
	const err = error as {
		response?: { data?: { error?: string } };
	};
	return err?.response?.data?.error ?? null;
}

/**
 * Extracts the structured `error_details` map from an API error envelope
 * (see `ApiErrorEnvelope.error_details`) — values here are plain data (IDs,
 * version numbers), never translated text, so they're safe to interpolate
 * into a locally translated string. Returns `null` when absent.
 */
export function getApiErrorDetails(
	error: unknown,
): Record<string, string> | null {
	const err = error as {
		response?: { data?: { error_details?: Record<string, string> } };
	};
	return err?.response?.data?.error_details ?? null;
}

/**
 * Seconds a rate-limited or locked-out caller should wait, from the
 * `retry_after_seconds` error detail or the `Retry-After` header. Returns
 * `null` when the server gave none.
 */
export function getRetryAfterSeconds(error: unknown): number | null {
	const fromDetails = Number(getApiErrorDetails(error)?.retry_after_seconds);
	if (Number.isFinite(fromDetails) && fromDetails > 0) return fromDetails;
	const header = (error as { response?: { headers?: Record<string, unknown> } })
		?.response?.headers?.["retry-after"];
	const fromHeader = Number(header);
	return Number.isFinite(fromHeader) && fromHeader > 0 ? fromHeader : null;
}

/**
 * Formats a wait as a localized duration ("15 minutes", "40 seconds"),
 * rounding up so the user is never told to retry too early.
 */
export function formatWait(seconds: number, locale: string): string {
	const minutes = seconds >= 60;
	return new Intl.NumberFormat(locale, {
		style: "unit",
		unit: minutes ? "minute" : "second",
		unitDisplay: "long",
	}).format(minutes ? Math.ceil(seconds / 60) : Math.ceil(seconds));
}

/**
 * The "too many attempts" sign-in message, naming the wait when the server
 * said how long it is. `t` and `locale` come from the `auth` namespace hook.
 */
export function tooManyAttemptsMessage(
	error: unknown,
	t: TFunction<"auth">,
	locale: string,
): string {
	const wait = getRetryAfterSeconds(error);
	return wait === null
		? t("login.errors.tooManyAttempts")
		: t("login.errors.tooManyAttemptsWait", {
				time: formatWait(wait, locale),
			});
}
