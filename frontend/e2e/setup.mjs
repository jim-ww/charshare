// Runs the production build in real browser engines, served the way GitHub
// Pages serves it. Needs `BASE_PATH=/charshare pnpm run build` first.
import { readdir, readFile } from 'node:fs/promises';
import { createServer } from 'node:http';
import { extname, join, normalize } from 'node:path';
import { after, before, beforeEach, describe } from 'node:test';
import playwright from 'playwright-core';

const BASE = '/charshare';
const DIST = new URL('../dist', import.meta.url).pathname;
const TYPES = {
	'.html': 'text/html; charset=utf-8', '.js': 'text/javascript', '.css': 'text/css', '.json': 'application/json',
	'.svg': 'image/svg+xml', '.png': 'image/png', '.wasm': 'application/wasm', '.gz': 'application/gzip'
};
const ENGINES = (process.env.E2E_BROWSERS ?? 'chromium,firefox,webkit').split(',');

const isCore = (path) => path.includes('core.wasm');
export const core = {
	/** Per-test override: (body, attempt) => { status, headers, body, delay }. */
	respond: () => ({}),
	requests: 0
};

const server = createServer(async (request, response) => {
	const path = decodeURIComponent(new URL(request.url, 'http://x').pathname);
	if (!path.startsWith(BASE)) return response.writeHead(404).end();
	const relative = normalize(path.slice(BASE.length)).replace(/^\/+/, '') || 'index.html';
	const read = (name) => readFile(join(DIST, name)).then((body) => ({ body, name }), () => null);
	const file = (await read(relative)) ?? (await read(`${relative}.html`));
	const found = file ?? (await read('200.html'));
	let reply = { status: file ? 200 : 404, headers: {}, body: found.body, delay: 0 };
	if (isCore(path)) reply = { ...reply, ...core.respond(found.body, ++core.requests) };
	await new Promise((resolve) => setTimeout(resolve, reply.delay));
	response.writeHead(reply.status, { 'content-type': TYPES[extname(found.name)] ?? 'application/octet-stream', ...reply.headers });
	response.end(reply.body);
});

export let origin;

/** Runs the tests in each engine. Every test gets a new browser profile in
 *  t.context, t.page and t.errors. */
export function inEachBrowser(tests) {
	before(async () => {
		await new Promise((resolve) => server.listen(0, '127.0.0.1', resolve));
		origin = `http://127.0.0.1:${server.address().port}${BASE}`;
	});
	after(() => server.close());
	for (const engine of ENGINES) {
		describe(engine, () => {
			const t = { engine };
			let browser;
			before(async () => {
				browser = await playwright[engine].launch({
					executablePath: process.env[`E2E_${engine.toUpperCase()}`],
					// The core's own connections can't be intercepted. A proxy that
					// doesn't exist keeps them from reaching real relays.
					proxy: { server: 'http://127.0.0.1:9', bypass: '127.0.0.1' }
				});
			});
			after(() => browser?.close());
			beforeEach(async () => {
				await t.context?.close();
				t.context = await browser.newContext();
				// Tests must not reach relays or any other real server.
				// Only http(s): WebKit also routes its internal blob: reads through here.
				await t.context.route((url) => url.protocol.startsWith('http') && url.hostname !== '127.0.0.1', (route) => route.abort());
				await t.context.routeWebSocket(/.*/, () => {});
				t.page = await t.context.newPage();
				t.errors = [];
				t.page.on('pageerror', (error) => t.errors.push(error.message));
				core.requests = 0;
				core.respond = () => ({});
			});
			tests(t);
		});
	}
}

export const CHARACTER = {
	id: 'pk:id', version: 1, name: 'Aria', media: [], description: '', personality: '', scenario: '', tags: [], nsfw: false,
	language: 'en', system_prompt: '', first_message: '', alternate_greetings: [], example_dialogues: [],
	comments_enabled: false, slideshow_enabled: false, forked_from: null, author: 'pk', created_at: 1, updated_at: 1,
	deleted: false, deleted_at: null
};

/** Runs operations in a core of their own, as another tab would, one after the
 *  other. Returns their results, or errors as text. */
export async function callCore(page, ...calls) {
	const worker = (await readdir(join(DIST, '_app/immutable/workers'))).find((name) => /^worker-.*\.js$/.test(name));
	return page.evaluate(async ({ url, calls }) => {
		const worker = new Worker(url, { type: 'module' });
		const next = () => new Promise((resolve) => (worker.onmessage = ({ data }) => (data.type === 'event' ? undefined : resolve(data))));
		await next();
		const results = [];
		for (const [id, [operation, input]] of calls.entries()) {
			worker.postMessage({ id, operation, input: JSON.stringify(input ?? null) });
			const { output, error, message } = await next();
			results.push(error ?? message ?? JSON.parse(output ?? 'null'));
		}
		worker.terminate();
		return results;
	}, { url: `${origin}/_app/immutable/workers/${worker}`, calls });
}

/** Adds documents to IndexedDB the way versions before the Go core did. Chats
 *  replace all that are there. */
export async function seedPage(page, documents, passphrase) {
	await page.goto(`${origin}/logo.png`); // same origin, but doesn't start the app
	await page.evaluate(async ({ documents, passphrase }) => {
		const base64 = (buffer) => btoa(Array.from(new Uint8Array(buffer), (byte) => String.fromCharCode(byte)).join(''));
		const random = (size) => crypto.getRandomValues(new Uint8Array(size));
		if (passphrase) {
			const encoder = new TextEncoder();
			const [salt, wrapIv] = [random(16), random(12)];
			const password = await crypto.subtle.importKey('raw', encoder.encode(passphrase), 'PBKDF2', false, ['deriveKey']);
			const wrapper = await crypto.subtle.deriveKey(
				{ name: 'PBKDF2', salt, iterations: 250_000, hash: 'SHA-256' }, password, { name: 'AES-GCM', length: 256 }, false, ['encrypt']
			);
			const key = await crypto.subtle.generateKey({ name: 'AES-GCM', length: 256 }, true, ['encrypt']);
			for (const [name, value] of Object.entries(documents)) {
				const iv = random(12);
				documents[name] = { iv: base64(iv), data: base64(await crypto.subtle.encrypt({ name: 'AES-GCM', iv }, key, encoder.encode(JSON.stringify(value)))) };
			}
			documents['charshare:encryption-meta'] = {
				version: 1, salt: base64(salt), iterations: 250_000, wrapIv: base64(wrapIv),
				wrappedDek: base64(await crypto.subtle.encrypt({ name: 'AES-GCM', iv: wrapIv }, wrapper, await crypto.subtle.exportKey('raw', key)))
			};
		}
		const database = await new Promise((resolve, reject) => {
			const request = indexedDB.open('keyval-store');
			request.onupgradeneeded = () => request.result.createObjectStore('keyval');
			request.onsuccess = () => resolve(request.result);
			request.onerror = () => reject(request.error);
		});
		const transaction = database.transaction('keyval', 'readwrite');
		if ('charshare:chats' in documents) transaction.objectStore('keyval').delete(IDBKeyRange.bound('charshare:chat-', 'charshare:chat-g'));
		for (const [name, value] of Object.entries(documents)) transaction.objectStore('keyval').put(value, name);
		await new Promise((resolve) => (transaction.oncomplete = resolve));
		database.close();
	}, { documents, passphrase });
}
