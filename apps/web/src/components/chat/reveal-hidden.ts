/**
 * Writes out characters that are invisible or change how the text around them
 * is read (control, zero-width, blank and bidirectional ones) as `\u{200b}`. For text
 * a person decides on, such as a command to approve: it must not look like
 * something else. Tabs and line breaks stay.
 */
export function revealHidden(text: string): string {
	return text.replace(
		/(?!\r?\n|\t)[\p{Cc}\p{Cf}\p{Default_Ignorable_Code_Point}\u2028\u2029\u2800]/gu,
		(c) => `\\u{${c.codePointAt(0)?.toString(16)}}`,
	);
}
