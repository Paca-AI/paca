import { render, screen } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { describe, expect, it, vi } from "vitest";

import { SearchableList } from "./searchable-list";

const item = (key: string) => ({
	key,
	label: key,
	onSelect: vi.fn(),
	content: <span>{key}</span>,
});

describe("SearchableList remote mode", () => {
	const remote = (over = {}) => ({
		query: "",
		onQueryChange: vi.fn(),
		hasMore: false,
		isLoadingMore: false,
		onLoadMore: vi.fn(),
		...over,
	});

	it("always shows the search box and reports typing instead of filtering locally", async () => {
		const r = remote();
		render(<SearchableList items={[item("alice"), item("bob")]} remote={r} />);
		await userEvent.type(screen.getByRole("combobox"), "z");
		expect(r.onQueryChange).toHaveBeenCalledWith("z");
		// Not filtered locally: the server owns the results.
		expect(screen.getByText("alice")).toBeInTheDocument();
		expect(screen.getByText("bob")).toBeInTheDocument();
	});

	it("offers load-more when the server has another page", async () => {
		const r = remote({ hasMore: true });
		render(<SearchableList items={[item("alice")]} remote={r} />);
		await userEvent.click(screen.getByRole("button", { name: /load more/i }));
		expect(r.onLoadMore).toHaveBeenCalledTimes(1);
	});

	it("hides pinned rows while a query is active", () => {
		render(
			<SearchableList
				items={[item("alice")]}
				pinned={<span>Unassigned</span>}
				remote={remote({ query: "al" })}
			/>,
		);
		expect(screen.queryByText("Unassigned")).not.toBeInTheDocument();
	});
});

describe("SearchableList keyboard", () => {
	const names = [
		"one",
		"two",
		"three",
		"four",
		"five",
		"six",
		"seven",
		"eight",
	];

	it("reaches the rows of a list too short for a search box", async () => {
		const items = [item("alice"), item("bob")];
		render(<SearchableList items={items} label="People" />);
		// No search box is shown, but the list holds the focus.
		expect(screen.queryByPlaceholderText("Search…")).not.toBeInTheDocument();
		expect(screen.getByRole("combobox", { name: "People" })).toHaveFocus();
		await userEvent.keyboard("{ArrowDown}{ArrowDown}{Enter}");
		expect(items[0].onSelect).not.toHaveBeenCalled();
		expect(items[1].onSelect).toHaveBeenCalledTimes(1);
	});

	it("does not act on a picked row from the keyboard", async () => {
		const items = names.map((n) => ({ ...item(n), selected: n === "one" }));
		render(<SearchableList items={items} />);
		await userEvent.keyboard("{ArrowDown}{Enter}");
		expect(items[0].onSelect).not.toHaveBeenCalled();
	});

	it("unpicks a picked row from the keyboard when several can be picked", async () => {
		const items = names.map((n) => ({ ...item(n), selected: n === "one" }));
		render(<SearchableList items={items} multiple />);
		await userEvent.keyboard("{ArrowDown}{Enter}");
		expect(items[0].onSelect).toHaveBeenCalledTimes(1);
	});
});
