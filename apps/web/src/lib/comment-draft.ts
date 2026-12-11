// Unsent comments on a task or doc are parked here, so that losing the
// activity pane does not lose what was typed in it: a reload (an expired
// session, a dropped network or VPN, a stray F5), a click on the backdrop that
// closes the task dialog, or switching to another task and back.
//
// localStorage, not sessionStorage as for the chat composer
// (lib/composer-draft.ts): a comment draft should also outlive a closed tab or
// a browser crash, like it does on GitHub. A draft holds no more than the
// task or doc it belongs to already shows, and it is dropped on send, when
// the composer is emptied, and after DRAFT_TTL_MS without a change.
const PREFIX = "paca.comment-draft:";
const DRAFT_TTL_MS = 14 * 24 * 60 * 60 * 1000;

interface StoredDraft {
	blocks: unknown[];
	savedAt: number;
}

export function commentDraftKey(projectId: string, entityId: string): string {
	return `${PREFIX}${projectId}:${entityId}`;
}

export function loadCommentDraft(
	key: string,
	now: number = Date.now(),
): unknown[] | null {
	try {
		const raw = window.localStorage.getItem(key);
		if (!raw) return null;
		const draft = JSON.parse(raw) as Partial<StoredDraft>;
		if (
			!Array.isArray(draft.blocks) ||
			draft.blocks.length === 0 ||
			typeof draft.savedAt !== "number" ||
			now - draft.savedAt > DRAFT_TTL_MS
		) {
			window.localStorage.removeItem(key);
			return null;
		}
		return draft.blocks;
	} catch {
		// Storage disabled (private mode, policy) or a corrupt entry: the
		// composer still works, the draft just is not restored.
		return null;
	}
}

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

/** Drops expired drafts of every task and doc, so abandoned ones do not pile
 *  up in storage. Cheap: it only touches keys with the draft prefix. */
export function pruneCommentDrafts(now: number = Date.now()): void {
	try {
		const keys: string[] = [];
		for (let i = 0; i < window.localStorage.length; i++) {
			const key = window.localStorage.key(i);
			if (key?.startsWith(PREFIX)) keys.push(key);
		}
		for (const key of keys) loadCommentDraft(key, now);
	} catch {
		// See loadCommentDraft.
	}
}
