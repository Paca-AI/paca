import type { TFunction } from "i18next";

import {
	ApiErrorCode,
	getApiErrorCode,
	getApiErrorDetails,
	getApiErrorMessage,
} from "@/lib/api-error";

/** Plugins published under the com.paca namespace are first-party. */
export function isOfficialPlugin(name: string): boolean {
	return name.startsWith("com.paca.");
}

/**
 * Resolves an install/upgrade mutation failure to a fully translated message
 * worth showing the admin. `PLUGIN_INCOMPATIBLE_HOST_VERSION` carries
 * request-specific detail (the required and running versions) as structured,
 * non-localized `error_details` — interpolated into a translated string here
 * rather than showing the server's English-only `error` text directly. Other
 * recognized codes get a plain friendly translated message; anything else
 * falls back to the raw server message, then a generic translated string.
 */
export function resolveMutationErrorMessage(
	err: unknown,
	t: TFunction<"plugins">,
): string {
	const code = getApiErrorCode(err);

	if (code === ApiErrorCode.PluginIncompatibleHostVersion) {
		const details = getApiErrorDetails(err);
		if (details?.required_version && details?.host_version) {
			return t("marketplace.card.errors.incompatibleHostVersion", {
				required: details.required_version,
				current: details.host_version,
			});
		}
		return t("marketplace.card.errors.incompatibleHostVersionGeneric");
	}

	const knownMessages: Partial<Record<string, string>> = {
		[ApiErrorCode.PluginAlreadyUpToDate]: t(
			"marketplace.card.errors.alreadyUpToDate",
		),
		[ApiErrorCode.PluginDowngradeNotAllowed]: t(
			"marketplace.card.errors.downgradeNotAllowed",
		),
		[ApiErrorCode.PluginNotFound]: t("marketplace.card.errors.notFound"),
		[ApiErrorCode.PluginNameTaken]: t("marketplace.card.errors.nameTaken"),
	};
	return (
		(code && knownMessages[code]) ??
		getApiErrorMessage(err) ??
		t("marketplace.card.errors.generic")
	);
}

/** The keys an approval-required error asks for; empty for any other error. */
export function keysNeedingApproval(err: unknown): string[] {
	if (getApiErrorCode(err) !== ApiErrorCode.PluginPermissionApprovalRequired) {
		return [];
	}
	return getApiErrorDetails(err)?.config_keys?.split(",") ?? [];
}

const SENSITIVE_FIELD_PREFIX = "sensitive_field:";
const WILDCARD_HOST_PREFIX = "outbound:*.";

/** Says what one privileged capability lets a plugin do. */
export function describeCapability(
	capability: string,
	t: TFunction<"plugins">,
): string {
	if (capability.startsWith(SENSITIVE_FIELD_PREFIX)) {
		return t("marketplace.card.permissions.capabilities.sensitiveField", {
			field: capability.slice(SENSITIVE_FIELD_PREFIX.length),
		});
	}
	if (capability.startsWith(WILDCARD_HOST_PREFIX)) {
		return t("marketplace.card.permissions.capabilities.wildcardHost", {
			pattern: capability.slice("outbound:".length),
		});
	}
	switch (capability) {
		case "ENCRYPTION_KEY":
			return t("marketplace.card.permissions.capabilities.encryptionKey");
		case "outbound:*":
			return t("marketplace.card.permissions.capabilities.anyHost");
		case "email.send":
			return t("marketplace.card.permissions.capabilities.sendEmail");
		case "users.password_set_token.issue":
			return t("marketplace.card.permissions.capabilities.passwordSetToken");
		default:
			return capability;
	}
}

export function describeCapabilities(
	capabilities: string[],
	t: TFunction<"plugins">,
): string {
	return capabilities.map((c) => describeCapability(c, t)).join("; ");
}

/**
 * Returns >0 if a is newer, 0 if equal, <0 if a is older.
 * Only strict "X.Y.Z" (or "vX.Y.Z") versions are accepted.
 * Pre-release identifiers and build metadata cause an error.
 */
export function compareSemver(a: string, b: string): number {
	const parse = (v: string): [number, number, number] => {
		v = v.replace(/^v/, "");
		// Reject build metadata
		if (v.includes("+")) {
			throw new Error(
				`Version "${v}" must not contain build metadata; only strict X.Y.Z versions are supported`,
			);
		}
		// Reject pre-release identifiers
		if (v.includes("-")) {
			throw new Error(
				`Version "${v}" must not contain pre-release identifiers; only strict X.Y.Z versions are supported`,
			);
		}
		const parts = v.split(".");
		if (parts.length !== 3) {
			throw new Error(`Expected major.minor.patch, got "${v}"`);
		}
		const nums = parts.map((p) => {
			const n = Number.parseInt(p, 10);
			if (Number.isNaN(n) || n < 0) {
				throw new Error(`Non-numeric version component "${p}" in "${v}"`);
			}
			return n;
		});
		return [nums[0], nums[1], nums[2]];
	};
	const pa = parse(a);
	const pb = parse(b);
	for (let i = 0; i < 3; i++) {
		const diff = pa[i] - pb[i];
		if (diff !== 0) return diff;
	}
	return 0;
}

/** Whether the catalogue's version is newer than the installed one. A version
 *  that is not X.Y.Z offers no update. */
export function hasUpdate(latest: string, installed: string): boolean {
	try {
		return compareSemver(latest, installed) > 0;
	} catch (err) {
		console.warn("Invalid plugin version", latest, installed, err);
		return false;
	}
}
