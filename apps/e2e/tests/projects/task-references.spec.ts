import { expect, test } from "@playwright/test";
import {
	API_URL,
	authRequest,
	createProject,
	newRunId,
	signIn,
} from "../helpers/e2e-api";

const blocks = (text: string) => [
	{ type: "paragraph", content: [{ type: "text", text, styles: {} }] },
];

test("edits descriptions normally and deliberately opens verified task references", async ({
	page,
	context,
	request,
}) => {
	// A long sequence of editor interactions (three new tabs, hover preview);
	// WebKit on a loaded CI runner needs more than the default 30s for it.
	test.slow();
	// Signs in afresh: the session global-setup saved is long gone (or revoked)
	// by the time this spec runs late in the suite.
	await signIn(page);
	await authRequest(request);
	const projectId = await createProject(request, `E2E_REFS_${newRunId()}`);
	const tasksUrl = `${API_URL}/projects/${projectId}/tasks`;
	try {
		const projectResponse = await request.get(
			`${API_URL}/projects/${projectId}`,
		);
		expect(projectResponse.ok()).toBeTruthy();
		const targetResponse = await request.post(tasksUrl, {
			data: { title: "Referenced task" },
		});
		expect(targetResponse.ok()).toBeTruthy();
		const project = (await projectResponse.json()).data;
		const target = (await targetResponse.json()).data;
		const key = `${project.task_id_prefix}-${target.task_number}`;
		const targetPath = `/projects/${projectId}/tasks/${target.id}`;
		const sourceResponse = await request.post(tasksUrl, {
			data: {
				title: "Referring task",
				description: blocks(`Depends on ${key} and uses UTF-8.`),
			},
		});
		expect(sourceResponse.ok()).toBeTruthy();
		const source = (await sourceResponse.json()).data;
		const commentResponse = await request.post(
			`${tasksUrl}/${source.id}/activities/comments`,
			{
				data: { content: blocks(`See ${key}.`) },
			},
		);
		expect(commentResponse.ok()).toBeTruthy();
		const sourcePath = `/projects/${projectId}/tasks/${source.id}`;
		await page.goto(sourcePath);

		const editor = page
			.locator('.bn-editor[contenteditable="true"]')
			.filter({ hasText: "Depends on" });
		const editableReference = editor.getByRole("link", { name: key });
		await expect(editableReference).toHaveCSS("cursor", "text");
		await expect(editor.getByRole("link", { name: "UTF-8" })).toHaveCount(0);
		await editableReference.click();
		await expect(page).toHaveURL(new RegExp(`${sourcePath}$`));
		await expect
			.poll(() =>
				editableReference.evaluate((element) => {
					const selection = window.getSelection();
					return (
						selection?.isCollapsed && element.contains(selection.anchorNode)
					);
				}),
			)
			.toBe(true);

		const modifier = process.platform === "darwin" ? "Meta" : "Control";
		await page.keyboard.down(modifier);
		try {
			await expect(editableReference).toHaveCSS("cursor", "pointer");
			const newTab = context.waitForEvent("page");
			await editableReference.click({ modifiers: [modifier] });
			const opened = await newTab;
			await expect(opened).toHaveURL(new RegExp(`${targetPath}$`));
			await opened.close();
		} finally {
			await page.keyboard.up(modifier);
		}
		await expect(editableReference).toHaveCSS("cursor", "text");
		await editableReference.click();
		const keyboardTab = context.waitForEvent("page");
		await page.keyboard.press(`${modifier}+Enter`);
		const openedWithKeyboard = await keyboardTab;
		await expect(openedWithKeyboard).toHaveURL(new RegExp(`${targetPath}$`));
		await openedWithKeyboard.close();

		const commentReference = page
			.locator(".bn-comment-display")
			.getByRole("link", { name: key });
		await expect(commentReference).toHaveCSS("cursor", "pointer");
		// The pointer still rests on the editor's reference from the click above,
		// whose own hover preview would be a second tooltip.
		await page.mouse.move(0, 0);
		await commentReference.focus();
		await expect(page.getByRole("tooltip")).toContainText("Referenced task");
		await page.keyboard.press("Enter");
		await expect(page).toHaveURL(new RegExp(`${targetPath}$`));
	} finally {
		await request.delete(`${API_URL}/projects/${projectId}`);
	}
});
