// Unsent comments on a task or doc are parked here, so that losing the
// activity pane does not lose what was typed in it: a reload (an expired
// session, a dropped network or VPN, a stray F5), a click on the backdrop that
// closes the task dialog, or switching to another task and back.
//
// localStorage, not sessionStorage as for the chat composer
// (lib/composer-draft.ts): a comment draft should also outlive a closed tab or
// a browser crash, like it does on GitHub. A draft is keyed by the signed-in
// user as well as the task or doc, so on a shared browser profile nobody gets
// another user's unsent text back, and every draft is removed on logout. It is
// also dropped on send, when the composer is emptied, and after DRAFT_TTL_MS
// without a change.
const PREFIX = "paca.comment-draft:";
const DRAFT_TTL_MS = 14 * 24 * 60 * 60 * 1000;

interface StoredDraft {
	blocks: unknown[];
	savedAt: number;
}

export function commentDraftKey(
	userId: string,
	projectId: string,
	entityId: string,
): string {
	return `${PREFIX}${userId}:${projectId}:${entityId}`;
}

function readDraft(key: string, now: number): StoredDraft | null {
	const raw = window.localStorage.getItem(key);
	if (!raw) return null;
	let draft: Partial<StoredDraft> | null = null;
	try {
		draft = JSON.parse(raw) as Partial<StoredDraft>;
	} catch {
		// Corrupt entry: removed below like any other unusable one.
	}
	if (
		!draft ||
		!Array.isArray(draft.blocks) ||
		draft.blocks.length === 0 ||
		typeof draft.savedAt !== "number" ||
		now - draft.savedAt > DRAFT_TTL_MS
	) {
		window.localStorage.removeItem(key);
		return null;
	}
	return draft as StoredDraft;
}

export function loadCommentDraft(
	key: string,
	now: number = Date.now(),
): unknown[] | null {
	try {
		return readDraft(key, now)?.blocks ?? null;
	} catch {
		// Storage disabled (private mode, policy): the composer still works,
		// the draft just is not restored.
		return null;
	}
}

/** Stores the composer's blocks, or removes the draft when there are none. */
export function saveCommentDraft(
	key: string,
	blocks: unknown[] | null,
	now: number = Date.now(),
): void {
	try {
		if (blocks && blocks.length > 0) {
			const draft: StoredDraft = { blocks, savedAt: now };
			window.localStorage.setItem(key, JSON.stringify(draft));
		} else {
			window.localStorage.removeItem(key);
		}
	} catch {
		// See loadCommentDraft. A full quota also lands here; the draft then
		// keeps its last saved state.
	}
}

/** After a send: removes the draft only while it still holds what was sent,
 *  so text typed after pressing Send is not thrown away with it. */
export function dropSentCommentDraft(key: string, sent: unknown[]): void {
	try {
		const raw = window.localStorage.getItem(key);
		if (!raw) return;
		const stored = (JSON.parse(raw) as Partial<StoredDraft>).blocks;
		if (JSON.stringify(stored) === JSON.stringify(sent)) {
			window.localStorage.removeItem(key);
		}
	} catch {
		// See loadCommentDraft.
	}
}

function draftKeys(): string[] {
	const keys: string[] = [];
	for (let i = 0; i < window.localStorage.length; i++) {
		const key = window.localStorage.key(i);
		if (key?.startsWith(PREFIX)) keys.push(key);
	}
	return keys;
}

/** Drops expired and corrupt drafts of every task and doc, so abandoned ones
 *  do not pile up in storage. Cheap: it only touches keys with the prefix. */
export function pruneCommentDrafts(now: number = Date.now()): void {
	try {
		for (const key of draftKeys()) readDraft(key, now);
	} catch {
		// See loadCommentDraft.
	}
}

/** Removes every draft; called on logout. */
export function clearCommentDrafts(): void {
	try {
		for (const key of draftKeys()) window.localStorage.removeItem(key);
	} catch {
		// See loadCommentDraft.
	}
}
