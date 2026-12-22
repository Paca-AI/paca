import { createHmac } from "node:crypto";
import {
	mkdirSync,
	readFileSync,
	rmSync,
	statSync,
	writeFileSync,
} from "node:fs";
import { tmpdir } from "node:os";
import { join } from "node:path";
import {
	type APIRequest,
	type APIRequestContext,
	type APIResponse,
	expect,
} from "@playwright/test";
import { API_URL, authRequest, RESTRICTED_PASSWORD } from "./e2e-api";

export type PlaywrightLike = { request: Pick<APIRequest, "newContext"> };

const B32 = "ABCDEFGHIJKLMNOPQRSTUVWXYZ234567";
const PERIOD_SECONDS = 30;

function base32Decode(input: string): Buffer {
	let bits = 0;
	let value = 0;
	const out: number[] = [];
	for (const ch of input.replace(/=+$/, "").toUpperCase()) {
		value = (value << 5) | B32.indexOf(ch);
		bits += 5;
		if (bits >= 8) {
			out.push((value >>> (bits - 8)) & 0xff);
			bits -= 8;
		}
	}
	return Buffer.from(out);
}

/** RFC 6238 code (SHA-1, 6 digits, 30 s) for an explicit time step. */
export function totpForStep(secret: string, step: number): string {
	const msg = Buffer.alloc(8);
	msg.writeBigUInt64BE(BigInt(step));
	const mac = createHmac("sha1", base32Decode(secret)).update(msg).digest();
	const off = mac[mac.length - 1] & 0x0f;
	const bin = mac.readUInt32BE(off) & 0x7fffffff;
	return String(bin % 1_000_000).padStart(6, "0");
}

const currentStep = () => Math.floor(Date.now() / 1000 / PERIOD_SECONDS);

// The server accepts a step only if it is newer than the last one it accepted
// (replay protection) and within one step of its clock. Remember what each
// secret has used so successive sign-ins in one test don't collide.
const lastStep = new Map<string, number>();
const PREVIOUS_STEP_MARGIN_SECONDS = 10;

/**
 * A code the server will accept now and has not seen: strictly newer than the
 * last one handed out for `secret`. Waits for the clock when the three-step
 * window (previous, current, next) has no unused step left.
 */
export async function freshCode(secret: string): Promise<string> {
	for (;;) {
		// One reading of the clock, so both values describe the same step.
		const seconds = Date.now() / 1000;
		const now = Math.floor(seconds / PERIOD_SECONDS);
		// The previous step stops being accepted when this one ends, so hand it
		// out only while there is time for the code to reach the server.
		const left = PERIOD_SECONDS - (seconds % PERIOD_SECONDS);
		const oldest = left > PREVIOUS_STEP_MARGIN_SECONDS ? now - 1 : now;
		const next = Math.max((lastStep.get(secret) ?? 0) + 1, oldest);
		if (next <= now + 1) {
			lastStep.set(secret, next);
			return totpForStep(secret, next);
		}
		await new Promise((r) => setTimeout(r, 1_000));
	}
}

/** Marks a step as already consumed outside freshCode (e.g. by the UI). */
export function noteUsed(secret: string): void {
	lastStep.set(secret, Math.max(lastStep.get(secret) ?? 0, currentStep()));
}

export async function errorCode(response: APIResponse): Promise<string> {
	const body = await response.json();
	return (body?.error_code ?? "") as string;
}

export interface Enrolled {
	secret: string;
	recoveryCodes: string[];
}

/** Turns MFA on for the signed-in user of `ctx`; returns the secret and codes. */
export async function enrollMfa(ctx: APIRequestContext): Promise<Enrolled> {
	const begin = await ctx.post(`${API_URL}/users/me/mfa/enroll`);
	expect(begin.ok()).toBeTruthy();
	const secret = (await begin.json()).data.secret as string;
	const confirm = await ctx.post(`${API_URL}/users/me/mfa/confirm`, {
		data: { code: await freshCode(secret) },
	});
	expect(confirm.ok()).toBeTruthy();
	const recoveryCodes = (await confirm.json()).data.recovery_codes as string[];
	return { secret, recoveryCodes };
}

/** POST /auth/login with no session carried over. */
export async function rawLogin(
	playwright: PlaywrightLike,
	username: string,
	password = RESTRICTED_PASSWORD,
): Promise<{ ctx: APIRequestContext; response: APIResponse }> {
	const ctx = await playwright.request.newContext();
	const response = await ctx.post(`${API_URL}/auth/login`, {
		data: { username, password },
	});
	return { ctx, response };
}

/** Step 2 of an MFA sign-in. */
export function verifyMfa(
	ctx: APIRequestContext,
	challenge: string,
	code: string,
): Promise<APIResponse> {
	return ctx.post(`${API_URL}/auth/mfa/verify`, { data: { challenge, code } });
}

/** Signs in fully (password, then code) and returns the authenticated context. */
export async function signInWithMfa(
	playwright: PlaywrightLike,
	username: string,
	code: string,
): Promise<APIRequestContext> {
	const { ctx, response } = await rawLogin(playwright, username);
	expect(response.ok()).toBeTruthy();
	const body = (await response.json()).data;
	expect(body.mfa_required).toBe(true);
	const verified = await verifyMfa(ctx, body.mfa_challenge, code);
	expect(verified.ok()).toBeTruthy();
	return ctx;
}

export interface Policy {
	privileged_roles: string[];
	require_mfa: boolean;
	ip_allow_list: string[];
}

export const DEFAULT_POLICY: Policy = {
	privileged_roles: ["*"],
	require_mfa: false,
	ip_allow_list: [],
};

/**
 * Admin-only: sends a login policy without taking the policy lock. Use it only
 * for writes that are expected to be refused (400/403), which change nothing;
 * a test that really changes the policy uses `enforcePolicy`.
 */
export async function putPolicy(
	admin: APIRequestContext,
	policy: Policy,
): Promise<APIResponse> {
	return admin.put(`${API_URL}/admin/auth-security`, { data: policy });
}

// The login policy is instance-wide, and spec files run on parallel workers
// (separate processes), so two tests that each enforce their own policy would
// overwrite each other's. A directory created with mkdir is an atomic
// cross-process lock: the worker that enforces a policy holds it until it calls
// `restorePolicy`.
const POLICY_LOCK = join(tmpdir(), "paca-e2e-login-policy.lock");
const POLICY_LOCK_STALE_MS = 120_000;
let holdsPolicyLock = false;

function lockIsStale(): boolean {
	try {
		const pid = Number(readFileSync(join(POLICY_LOCK, "pid"), "utf8"));
		if (pid) {
			try {
				process.kill(pid, 0);
			} catch {
				return true; // its holder is gone (a crashed or killed run)
			}
		}
		return Date.now() - statSync(POLICY_LOCK).mtimeMs > POLICY_LOCK_STALE_MS;
	} catch {
		return false; // being created or removed right now: just retry
	}
}

async function acquirePolicyLock(): Promise<void> {
	if (holdsPolicyLock) return;
	for (;;) {
		try {
			mkdirSync(POLICY_LOCK);
			writeFileSync(join(POLICY_LOCK, "pid"), String(process.pid));
			holdsPolicyLock = true;
			return;
		} catch (err) {
			if ((err as NodeJS.ErrnoException).code !== "EEXIST") throw err;
			if (lockIsStale()) rmSync(POLICY_LOCK, { recursive: true, force: true });
			else await new Promise((resolve) => setTimeout(resolve, 200));
		}
	}
}

/**
 * Enforces `policy` on the instance for the rest of this test. Waits until no
 * other worker is enforcing one; the caller must `restorePolicy` afterwards
 * (in an afterEach or a finally) to hand it back.
 */
export async function enforcePolicy(
	admin: APIRequestContext,
	policy: Policy,
): Promise<APIResponse> {
	await acquirePolicyLock();
	return putPolicy(admin, policy);
}

/**
 * Puts the instance policy back to its install default (nothing enforced) and
 * releases the lock. Does nothing unless this worker enforced a policy, so it
 * never resets a policy another worker's test is relying on.
 */
export async function restorePolicy(admin: APIRequestContext): Promise<void> {
	if (!holdsPolicyLock) return;
	try {
		await authRequest(admin);
		await putPolicy(admin, DEFAULT_POLICY);
	} finally {
		rmSync(POLICY_LOCK, { recursive: true, force: true });
		holdsPolicyLock = false;
	}
}

export async function setUserCidrs(
	admin: APIRequestContext,
	userId: string,
	cidrs: string[],
): Promise<APIResponse> {
	return admin.put(`${API_URL}/admin/users/${userId}/allowed-cidrs`, {
		data: { allowed_cidrs: cidrs },
	});
}
