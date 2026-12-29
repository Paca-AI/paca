// Per-event authorization.
//
// A project room only says an account may possibly receive a kind of event
// (some role gives it the namespace's read action, maybe on a single sprint's
// tasks). IAM can still exclude one task or one conversation from such an
// account, and the REST routes honour that, so an event is delivered to a
// socket only after the API confirms the socket's account holds the event's
// action on the event's resource. This module owns that question: it asks the
// API's IAM engine in batches, caches the answers briefly, and keeps the
// events of one resource in order.
//
// Nothing here decides anything itself — no policy, no wildcard matching. A
// cached answer is only ever the API's, and it is dropped when the API
// announces an IAM change (see AccessDecider.flush).

import type { DefaultEventsMap, RemoteSocket } from "socket.io";
import {
	type AccessQuery,
	ApiRequestError,
	checkAccess,
	fetchDocLocked,
} from "./api-client.ts";

const DEFAULT_TTL_MS = 30_000;
// The API refuses more than this many checks per request.
const MAX_BATCH = 200;
const SWEEP_THRESHOLD = 10_000;

export interface Viewer {
	userId: string;
	rawToken: string;
	// Set for a socket held by another replica: its token stays there (rawToken
	// is empty here) and that replica asks the API (see collab-cluster.ts).
	check?: (projectId: string, queries: AccessQuery[]) => Promise<boolean[]>;
	// The same for a document's source lock.
	locked?: (projectId: string, docId: string) => Promise<boolean>;
	// Projects this socket receives through the sync protocol (see sync.ts).
	// For those, a logged event reaches the socket as a "sync:changes" batch,
	// not as a legacy "event".
	syncProjects?: Set<string>;
}

interface Entry {
	expires: number;
	allowed: Promise<boolean>;
}

interface Waiter {
	query: AccessQuery;
	resolve: (allowed: boolean) => void;
	reject: (err: unknown) => void;
}

interface Batch {
	viewer: Viewer;
	projectId: string;
	waiters: Waiter[];
}

export interface AccessDeciderOptions {
	ttlMs?: number;
	check?: typeof checkAccess;
	docLocked?: typeof fetchDocLocked;
}

export class AccessDecider {
	private readonly cache = new Map<string, Entry>();
	private readonly batches = new Map<string, Batch>();
	private readonly ttlMs: number;
	private readonly check: typeof checkAccess;
	private readonly docLocked: typeof fetchDocLocked;
	// Document id -> until when it is known to be unlocked. Only that answer
	// is kept: it is a property of the document, so it serves every viewer,
	// while a locked one is asked again so an unlock takes effect at once.
	private readonly unlocked = new Map<string, number>();
	// Bumped by forgetLock, so an answer asked before it is not cached.
	private lockGeneration = 0;
	// Tells apart the viewers whose token is held by another replica.
	private readonly remoteViewers = new WeakMap<Viewer, number>();
	private remoteViewerCount = 0;

	constructor(
		private readonly apiUrl: string,
		{ ttlMs, check, docLocked }: AccessDeciderOptions = {},
	) {
		this.ttlMs = ttlMs ?? DEFAULT_TTL_MS;
		this.check = check ?? checkAccess;
		this.docLocked = docLocked ?? fetchDocLocked;
	}

	// can resolves true only on a positive answer from the API. A failure is
	// not cached, so the next event retries; it rejects so the caller can log
	// it and fail closed.
	can(viewer: Viewer, projectId: string, query: AccessQuery): Promise<boolean> {
		const key = `${this.credential(viewer)}\u0000${query.action}\u0000${query.resource}`;
		const now = Date.now();
		const hit = this.cache.get(key);
		if (hit && hit.expires > now) return hit.allowed;

		if (this.cache.size >= SWEEP_THRESHOLD) {
			for (const [k, e] of this.cache) {
				if (e.expires <= now) this.cache.delete(k);
			}
		}
		const allowed = new Promise<boolean>((resolve, reject) => {
			this.enqueue(viewer, projectId, { query, resolve, reject });
		});
		const entry = { expires: now + this.ttlMs, allowed };
		this.cache.set(key, entry);
		allowed.catch(() => {
			if (this.cache.get(key) === entry) this.cache.delete(key);
		});
		return allowed;
	}

	// ask puts the queries to the API with the viewer's own token, past the
	// cache and in the order given: for a check another replica caches.
	async ask(
		viewer: Viewer,
		projectId: string,
		queries: AccessQuery[],
	): Promise<boolean[]> {
		return this.check(this.apiUrl, viewer.rawToken, projectId, queries);
	}

	// locked resolves true when the document is a locked managed copy, which
	// refuses content edits. A failure rejects, like can.
	async locked(
		viewer: Viewer,
		projectId: string,
		docId: string,
	): Promise<boolean> {
		if ((this.unlocked.get(docId) ?? 0) > Date.now()) return false;
		const generation = this.lockGeneration;
		const locked = viewer.locked
			? await viewer.locked(projectId, docId)
			: await this.askLocked(viewer, projectId, docId);
		if (!locked && generation === this.lockGeneration) {
			const now = Date.now();
			if (this.unlocked.size >= SWEEP_THRESHOLD) {
				for (const [id, until] of this.unlocked) {
					if (until <= now) this.unlocked.delete(id);
				}
			}
			this.unlocked.set(docId, now + this.ttlMs);
		}
		return locked;
	}

	// askLocked is locked past the cache, like ask.
	askLocked(
		viewer: Viewer,
		projectId: string,
		docId: string,
	): Promise<boolean> {
		return this.docLocked(this.apiUrl, viewer.rawToken, projectId, docId);
	}

	// forgetLock drops what is known about a document's lock: it changed.
	forgetLock(docId: string): void {
		this.lockGeneration++;
		this.unlocked.delete(docId);
	}

	// flush forgets every cached answer. Called when the API announces that a
	// role or an attachment changed: the next event is checked afresh. A check
	// already in flight still answers its own waiters, but is no longer cached.
	flush(): void {
		this.cache.clear();
	}

	// credential is what an answer is cached and batched under: the account
	// and the token the API was asked with. Sharing across an account's tokens
	// would let a signed-out one ride on a live one's answer and never be
	// found out.
	private credential(viewer: Viewer): string {
		if (!viewer.check) return `${viewer.userId}\u0000${viewer.rawToken}`;
		let n = this.remoteViewers.get(viewer);
		if (n === undefined) {
			n = ++this.remoteViewerCount;
			this.remoteViewers.set(viewer, n);
		}
		return `${viewer.userId}\u0000\u0000${n}`;
	}

	private enqueue(viewer: Viewer, projectId: string, waiter: Waiter): void {
		const key = `${this.credential(viewer)}\u0000${projectId}`;
		let batch = this.batches.get(key);
		if (!batch) {
			batch = { viewer, projectId, waiters: [] };
			this.batches.set(key, batch);
			// A microtask, not a timer: everything asked in the same turn of
			// the event loop (one event fanning out to a room's sockets) shares
			// the request, and nothing waits on a delay.
			queueMicrotask(() => void this.send(key));
		}
		batch.waiters.push(waiter);
	}

	private async send(key: string): Promise<void> {
		const batch = this.batches.get(key);
		this.batches.delete(key);
		if (!batch) return;
		for (let i = 0; i < batch.waiters.length; i += MAX_BATCH) {
			const chunk = batch.waiters.slice(i, i + MAX_BATCH);
			try {
				const queries = chunk.map((w) => w.query);
				const answers = batch.viewer.check
					? await batch.viewer.check(batch.projectId, queries)
					: await this.ask(batch.viewer, batch.projectId, queries);
				chunk.forEach((w, j) => {
					w.resolve(answers[j] === true);
				});
			} catch (err) {
				for (const w of chunk) w.reject(err);
			}
		}
	}
}

// KeyedQueue runs jobs with the same key one after another, so the events of
// one resource keep their order even when an earlier one waits on an access
// check. Jobs of different keys run concurrently.
export class KeyedQueue {
	private readonly tails = new Map<string, Promise<void>>();

	run(key: string, job: () => Promise<void>): void {
		const prev = this.tails.get(key) ?? Promise.resolve();
		const next = prev.then(job, job).then(
			() => undefined,
			() => undefined,
		);
		this.tails.set(key, next);
		void next.then(() => {
			if (this.tails.get(key) === next) {
				this.tails.delete(key);
			}
		});
	}
}

// deliverToReaders emits the event to each socket of `sockets` whose account
// may perform query.action on query.resource. A socket whose token the API
// rejects (401) is disconnected so it reconnects with a fresh one; any other
// failure skips that socket for this event.
export async function deliverToReaders(
	sockets: RemoteSocket<DefaultEventsMap, Viewer>[],
	decider: AccessDecider,
	projectId: string,
	query: AccessQuery,
	event: { type: string; payload: Record<string, unknown> },
	onError: (err: unknown, userId: string) => void,
	// logged: the event is in the project's change log, so sockets that sync
	// the project get it from there.
	logged = false,
): Promise<void> {
	await Promise.all(
		sockets.map(async (s) => {
			if (logged && s.data.syncProjects?.has(projectId)) return;
			try {
				if (await decider.can(s.data, projectId, query)) {
					s.emit("event", event);
				}
			} catch (err) {
				onError(err, s.data.userId);
				if (err instanceof ApiRequestError && err.status === 401) {
					s.disconnect(true);
				}
			}
		}),
	);
}
