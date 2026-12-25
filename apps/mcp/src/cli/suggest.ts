/** The candidate closest to a mistyped word, if any is close enough. */
export function suggest(
	word: string,
	candidates: string[],
): string | undefined {
	const scored = candidates
		.map((candidate) => ({ candidate, edits: distance(word, candidate) }))
		.sort((a, b) => a.edits - b.edits);
	const best = scored[0];
	return best && best.edits <= 2 && best.edits < word.length
		? best.candidate
		: undefined;
}

/** Levenshtein distance. */
function distance(a: string, b: string): number {
	let row = Array.from({ length: b.length + 1 }, (_, i) => i);
	for (let i = 1; i <= a.length; i++) {
		const next = [i];
		for (let j = 1; j <= b.length; j++) {
			next[j] = Math.min(
				row[j] + 1,
				next[j - 1] + 1,
				row[j - 1] + (a[i - 1] === b[j - 1] ? 0 : 1),
			);
		}
		row = next;
	}
	return row[b.length];
}
