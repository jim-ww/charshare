// Runs the production build in real browser engines, served the way GitHub
// Pages serves it. Needs `BASE_PATH=/charshare pnpm run build` first.
import { readFile } from 'node:fs/promises';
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
				browser = await playwright[engine].launch({ executablePath: process.env[`E2E_${engine.toUpperCase()}`] });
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
