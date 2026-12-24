/**
 * Fetches plugin module source. Whatever comes back is import()ed into this
 * process, so this is deliberately stricter than a plain fetch().
 */

import { lookup } from "node:dns";
import { request as httpRequest, type IncomingMessage } from "node:http";
import { request as httpsRequest } from "node:https";
import type { LookupFunction } from "node:net";

/** Plugin bundles are single ESM files, well under this. */
export const MAX_PLUGIN_MODULE_BYTES = 10 * 1024 * 1024;
const TIMEOUT_MS = 30_000;

/**
 * A DNS lookup that fails for blocked addresses. It is the lookup the
 * connection itself uses, so a name can't pass a check and then resolve
 * somewhere else (DNS rebinding).
 */
function guardedLookup(
	isBlockedAddress: (ip: string) => boolean,
): LookupFunction {
	return (hostname, options, callback) => {
		lookup(hostname, { ...options, all: true }, (error, addresses) => {
			if (error) return callback(error, "", 0);
			const blocked = addresses.find((a) => isBlockedAddress(a.address));
			if (blocked) {
				const refusal = new Error(
					`Plugin entry URL hostname "${hostname}" resolves to private/internal IP "${blocked.address}"`,
				);
				return callback(refusal, "", 0);
			}
			if (options.all) return callback(null, addresses);
			callback(null, addresses[0].address, addresses[0].family);
		});
	};
}

/**
 * Returns the body at `url`. Redirects are not followed: only this URL was
 * vetted, and a redirect could lead anywhere.
 */
export async function fetchModuleSource(
	url: string,
	isBlockedAddress?: (ip: string) => boolean,
): Promise<string> {
	const target = new URL(url);
	const request = target.protocol === "https:" ? httpsRequest : httpRequest;
	const signal = AbortSignal.timeout(TIMEOUT_MS);

	const response = await new Promise<IncomingMessage>((resolve, reject) => {
		request(target, {
			// A reused connection would skip the lookup.
			agent: false,
			signal,
			lookup: isBlockedAddress && guardedLookup(isBlockedAddress),
		})
			.on("response", resolve)
			.on("error", reject)
			.end();
	});

	try {
		const status = response.statusCode ?? 0;
		if (status < 200 || status >= 300) {
			throw new Error(
				`Failed to fetch plugin module from ${url}: ${status} ${response.statusMessage}`,
			);
		}
		const chunks: Buffer[] = [];
		let size = 0;
		for await (const chunk of response) {
			size += chunk.length;
			if (size > MAX_PLUGIN_MODULE_BYTES) {
				throw new Error(
					`Plugin module at ${url} is larger than ${MAX_PLUGIN_MODULE_BYTES} bytes`,
				);
			}
			chunks.push(chunk);
		}
		return Buffer.concat(chunks).toString("utf8");
	} finally {
		response.destroy();
	}
}
