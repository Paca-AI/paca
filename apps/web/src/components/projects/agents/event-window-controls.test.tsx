import { act, render, screen } from "@testing-library/react";
import { useState } from "react";
import { beforeEach, describe, expect, it, vi } from "vitest";

const viewport = vi.hoisted(() => ({
	state: { isAtBottom: true, scrollToBottom: vi.fn() },
}));

vi.mock("@/components/ui/message-scroller", () => ({
	useMessageScrollerScrollable: () => ({
		start: false,
		end: !viewport.state.isAtBottom,
	}),
	useMessageScroller: () => ({ scrollToEnd: viewport.state.scrollToBottom }),
}));
vi.mock("react-i18next", () => ({
	useTranslation: () => ({ t: (k: string) => k }),
}));

import { TailFollowIndicator } from "./event-window-controls";

function Harness({
	initialFollowing = true,
	newBelow = 0,
	tailKey,
	expose,
}: {
	initialFollowing?: boolean;
	newBelow?: number;
	tailKey?: string;
	expose: (api: { jump: () => void; following: () => boolean }) => void;
}) {
	const [following, setFollowing] = useState(initialFollowing);
	const [jumpCount, setJumpCount] = useState(0);
	const jump = () => {
		setFollowing(true);
		setJumpCount((n) => n + 1);
	};
	expose({ jump, following: () => following });
	return (
		<>
			<span data-testid="following">{String(following)}</span>
			<TailFollowIndicator
				newBelow={newBelow}
				setFollowing={setFollowing}
				jumpToLatest={jump}
				jumpCount={jumpCount}
				tailKey={tailKey}
			/>
		</>
	);
}

describe("TailFollowIndicator", () => {
	beforeEach(() => {
		viewport.state = { isAtBottom: true, scrollToBottom: vi.fn() };
	});

	it("does not scroll on mount", () => {
		render(<Harness expose={() => {}} />);
		expect(viewport.state.scrollToBottom).not.toHaveBeenCalled();
	});

	it("keeps following after jumpToLatest while the viewport is not at the bottom", () => {
		viewport.state.isAtBottom = false;
		let api!: { jump: () => void };
		render(<Harness initialFollowing={false} expose={(a) => (api = a)} />);
		expect(screen.getByTestId("following").textContent).toBe("false");

		act(() => api.jump());

		expect(screen.getByTestId("following").textContent).toBe("true");
		expect(viewport.state.scrollToBottom).toHaveBeenCalledTimes(1);
		expect(viewport.state.scrollToBottom).toHaveBeenCalledWith({
			behavior: "auto",
		});
	});

	it("mirrors viewport changes into following", () => {
		viewport.state.isAtBottom = true;
		const { rerender } = render(<Harness expose={() => {}} />);
		viewport.state = { ...viewport.state, isAtBottom: false };
		rerender(<Harness expose={() => {}} />);
		expect(screen.getByTestId("following").textContent).toBe("false");
	});

	it("scrolls once per jump when the pill is clicked", () => {
		viewport.state.isAtBottom = false;
		render(<Harness initialFollowing={false} newBelow={2} expose={() => {}} />);
		act(() => screen.getByRole("button").click());
		expect(viewport.state.scrollToBottom).toHaveBeenCalledTimes(1);
	});

	it("stays at the tail when a message arrives while the reader is there", () => {
		const { rerender } = render(<Harness tailKey="1" expose={() => {}} />);
		rerender(<Harness tailKey="2" expose={() => {}} />);
		expect(viewport.state.scrollToBottom).toHaveBeenCalledTimes(1);
		expect(viewport.state.scrollToBottom).toHaveBeenCalledWith({
			behavior: "auto",
		});
	});

	it("leaves a reader of older messages where they are when a message arrives", () => {
		viewport.state.isAtBottom = false;
		const { rerender } = render(
			<Harness initialFollowing={false} tailKey="1" expose={() => {}} />,
		);
		rerender(
			<Harness initialFollowing={false} tailKey="2" expose={() => {}} />,
		);
		expect(viewport.state.scrollToBottom).not.toHaveBeenCalled();
	});
});
