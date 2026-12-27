import { render, screen, waitFor } from "@testing-library/react";
import { describe, expect, it, vi } from "vitest";
import { readMobi } from "./mobi-document";
import MobiPreview from "./mobi-preview";

vi.mock("./mobi-document", () => ({ readMobi: vi.fn() }));

const buffer = new ArrayBuffer(0);

describe("MobiPreview", () => {
	it("releases the book when the preview closes", async () => {
		const close = vi.fn();
		vi.mocked(readMobi).mockResolvedValue({ page: "<p>Story</p>", close });
		const { unmount } = render(<MobiPreview name="a.mobi" buffer={buffer} />);
		await waitFor(() => expect(screen.getByTitle("a.mobi")).toBeTruthy());
		expect(close).not.toHaveBeenCalled();
		unmount();
		expect(close).toHaveBeenCalledOnce();
	});

	it("releases a book that arrives after the preview closed", async () => {
		const close = vi.fn();
		vi.mocked(readMobi).mockResolvedValue({ page: "<p>Story</p>", close });
		render(<MobiPreview name="a.mobi" buffer={buffer} />).unmount();
		await waitFor(() => expect(close).toHaveBeenCalledOnce());
	});
});
