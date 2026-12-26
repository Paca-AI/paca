import { useEffect, useState } from "react";
import { type MobiBook, readMobi } from "./mobi-document";
import { PreviewStatus } from "./preview-status";

export default function MobiPreview({
	name,
	buffer,
}: {
	name: string;
	buffer: ArrayBuffer;
}) {
	const [book, setBook] = useState<MobiBook | null>(null);
	const [failed, setFailed] = useState(false);

	// Not a query: the book holds blob: URLs that must go when the preview does.
	useEffect(() => {
		let opened: MobiBook | undefined;
		let closed = false;
		readMobi(buffer).then(
			(result) => {
				if (closed) return result.close();
				opened = result;
				setBook(result);
			},
			() => {
				if (!closed) setFailed(true);
			},
		);
		return () => {
			closed = true;
			opened?.close();
		};
	}, [buffer]);

	if (!book) return <PreviewStatus failed={failed} />;
	return (
		<iframe
			title={name}
			srcDoc={book.page}
			// Same origin only so the book's own blob: images load; never scripts.
			sandbox="allow-same-origin"
			className="h-full w-full bg-white"
		/>
	);
}
