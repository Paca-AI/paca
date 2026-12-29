// Which tabs' failed requests the built background worker keeps: dist/ is
// loaded against a fake `chrome`, so the buffers can be read per tab.
// `npm run build` first.
import assert from "node:assert/strict";
import { test } from "node:test";

const WORKER = new URL("../dist/background/index.js", import.meta.url).href;
const PACA = "https://paca.example:3000";
const PREVIEW = "https://paca.example:41000/app";

const event = () => {
	const listeners = [];
	return {
		addListener: (l) => listeners.push(l),
		emit: (...args) => listeners.map((l) => l(...args)),
	};
};

const area = (data) => ({
	data,
	get: async (key) => structuredClone({ [key]: data[key] }),
	set: async (values) => void Object.assign(data, structuredClone(values)),
});

const settle = () => new Promise((resolve) => setImmediate(resolve));

let loads = 0;

/** Starts the worker; pass a previous one's storage to restart it. */
async function startWorker(
	local = area({ trustedPacaOrigins: [PACA] }),
	session = area({}),
) {
	const webRequest = {
		onBeforeRequest: event(),
		onCompleted: event(),
		onErrorOccurred: event(),
	};
	const tabs = { onRemoved: event() };
	const onMessage = event();
	const onChanged = event();
	globalThis.chrome = {
		webRequest,
		tabs,
		runtime: { onMessage },
		storage: { local, session, onChanged },
	};
	await import(`${WORKER}?${loads++}`);

	const send = (message, tabId, url = PREVIEW) =>
		new Promise((resolve) => {
			const [async_] = onMessage.emit(
				message,
				{ tab: { id: tabId }, url },
				resolve,
			);
			if (!async_) resolve();
		});

	return {
		local,
		session,
		async navigate(tabId, url) {
			webRequest.onBeforeRequest.emit({ tabId, url, type: "main_frame" });
			await settle();
		},
		async fail(tabId, url) {
			webRequest.onCompleted.emit({
				tabId,
				url,
				method: "GET",
				statusCode: 404,
			});
			await settle();
		},
		async capture(tabId, capture) {
			await send({ type: "PACA_SET_CAPTURE", capture }, tabId);
			await settle();
		},
		async buffered(tabId) {
			const { requests } = await send(
				{ type: "PACA_GET_FAILED_REQUESTS" },
				tabId,
			);
			return requests.map((r) => r.url);
		},
		async revoke() {
			await local.set({ trustedPacaOrigins: [] });
			onChanged.emit({}, "local");
			await settle();
		},
	};
}

test("keeps nothing from a tab on another hostname", async () => {
	const worker = await startWorker();
	await worker.navigate(1, "https://bank.example/account");
	await worker.fail(1, "https://bank.example/api?token=secret");
	assert.deepEqual(await worker.buffered(1), []);
});

test("keeps nothing from a tab it never saw load", async () => {
	const worker = await startWorker();
	await worker.fail(1, "https://bank.example/api");
	assert.deepEqual(await worker.buffered(1), []);
});

test("keeps nothing until an instance is approved", async () => {
	const worker = await startWorker(area({}));
	await worker.navigate(1, PREVIEW);
	await worker.fail(1, "https://paca.example:41000/a");
	assert.deepEqual(await worker.buffered(1), []);
});

test("keeps a preview's failures, from page load on", async () => {
	const worker = await startWorker();
	await worker.navigate(1, PREVIEW);
	await worker.fail(1, "https://paca.example:41000/during-load");
	await worker.capture(1, true);
	await worker.fail(1, "https://cdn.example/later");
	assert.deepEqual(await worker.buffered(1), [
		"https://paca.example:41000/during-load",
		"https://cdn.example/later",
	]);
});

test("stops for a page on the hostname that is not a preview", async () => {
	const worker = await startWorker();
	await worker.navigate(1, `${PACA}/projects`);
	await worker.capture(1, false);
	await worker.fail(1, `${PACA}/api/v1/thing`);
	assert.deepEqual(await worker.buffered(1), []);
});

test("stops when the tab leaves for another site", async () => {
	const worker = await startWorker();
	await worker.navigate(1, PREVIEW);
	await worker.capture(1, true);
	await worker.navigate(1, "https://mail.example/");
	await worker.fail(1, "https://mail.example/inbox");
	assert.deepEqual(await worker.buffered(1), []);
});

test("starts when an already open preview is approved", async () => {
	const worker = await startWorker(area({}));
	await worker.navigate(1, PREVIEW);
	await worker.fail(1, "https://paca.example:41000/before");
	await worker.capture(1, true);
	await worker.fail(1, "https://paca.example:41000/after");
	assert.deepEqual(await worker.buffered(1), [
		"https://paca.example:41000/after",
	]);
});

test("stops when the instance is revoked", async () => {
	const worker = await startWorker();
	await worker.navigate(1, PREVIEW);
	await worker.capture(1, true);
	await worker.revoke();
	await worker.fail(1, "https://paca.example:41000/a");
	assert.deepEqual(await worker.buffered(1), []);
});

test("keeps capturing a preview after the worker restarts", async () => {
	const first = await startWorker();
	await first.navigate(1, PREVIEW);
	await first.capture(1, true);

	const second = await startWorker(first.local, first.session);
	await second.fail(1, "https://paca.example:41000/a");
	await second.fail(2, "https://bank.example/api");
	assert.deepEqual(await second.buffered(1), ["https://paca.example:41000/a"]);
	assert.deepEqual(await second.buffered(2), []);
});
