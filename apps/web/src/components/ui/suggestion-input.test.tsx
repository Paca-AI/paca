import { render, screen, waitFor } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { useState } from "react";
import { describe, expect, it } from "vitest";

import { SuggestionInput } from "./suggestion-input";

function Field({ initial = "" }: { initial?: string }) {
	const [value, setValue] = useState(initial);
	return (
		<>
			<SuggestionInput
				aria-label="Action"
				suggestions={["tasks:read", "tasks:write", "docs:read"]}
				value={value}
				onValueChange={setValue}
			/>
			<button type="button">elsewhere</button>
			<output>{value}</output>
		</>
	);
}

const input = () => screen.getByRole("combobox", { name: "Action" });
const offered = () =>
	screen.queryAllByRole("option").map((option) => option.textContent);

describe("SuggestionInput", () => {
	it("narrows the suggestions as you type and takes the picked one", async () => {
		const user = userEvent.setup();
		render(<Field />);

		await user.type(input(), "write");
		expect(offered()).toEqual(["tasks:write"]);
		await user.click(screen.getByRole("option", { name: "tasks:write" }));

		expect(input()).toHaveValue("tasks:write");
	});

	it.each([
		"{Tab}",
		"{Escape}{Tab}",
		"{Enter}{Tab}",
	])("keeps text matching no suggestion after %s", async (keys) => {
		const user = userEvent.setup();
		render(<Field />);

		await user.type(input(), "tasks:*");
		await user.keyboard(keys);

		expect(input()).toHaveValue("tasks:*");
		expect(screen.getByRole("status")).toHaveTextContent("tasks:*");
	});

	it("keeps a partial match when focus moves on by click", async () => {
		const user = userEvent.setup();
		render(<Field />);

		await user.type(input(), "task");
		// The open list hides the rest of the page from role queries.
		await user.click(screen.getByText("elsewhere"));

		await waitFor(() => expect(offered()).toEqual([]));
		expect(input()).toHaveValue("task");
	});

	it("offers every suggestion again once one is chosen", async () => {
		const user = userEvent.setup();
		render(<Field initial="docs:read" />);

		await user.click(input());

		expect(offered()).toEqual(["tasks:read", "tasks:write", "docs:read"]);
	});

	it("can be emptied after a pick", async () => {
		const user = userEvent.setup();
		render(<Field initial="docs:read" />);

		await user.clear(input());
		await user.tab();

		expect(input()).toHaveValue("");
	});
});
