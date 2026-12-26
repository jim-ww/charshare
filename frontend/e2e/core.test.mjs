// Runs the production build in real browser engines, served the way GitHub
// Pages serves it. Needs `BASE_PATH=/charshare pnpm run build` first.
import assert from 'node:assert/strict';
import { readFile } from 'node:fs/promises';
import { createServer } from 'node:http';
import { extname, join, normalize } from 'node:path';
import { after, before, beforeEach, describe, it } from 'node:test';
import { crc32, deflateSync, gunzipSync } from 'node:zlib';
import playwright from 'playwright-core';

const BASE = '/charshare';
const DIST = new URL('../dist', import.meta.url).pathname;
const TYPES = {
	'.html': 'text/html; charset=utf-8', '.js': 'text/javascript', '.css': 'text/css', '.json': 'application/json',
	'.svg': 'image/svg+xml', '.png': 'image/png', '.wasm': 'application/wasm', '.gz': 'application/gzip'
};
const ENGINES = (process.env.E2E_BROWSERS ?? 'chromium,firefox,webkit').split(',');

const isCore = (path) => path.includes('core.wasm');
/** Per-test override for core requests: (body, attempt) => { status, headers, body, delay }. */
let coreResponse;
let coreRequests;

const server = createServer(async (request, response) => {
	const path = decodeURIComponent(new URL(request.url, 'http://x').pathname);
	if (!path.startsWith(BASE)) return response.writeHead(404).end();
	const relative = normalize(path.slice(BASE.length)).replace(/^\/+/, '') || 'index.html';
	const read = (name) => readFile(join(DIST, name)).then((body) => ({ body, name }), () => null);
	const file = (await read(relative)) ?? (await read(`${relative}.html`));
	const found = file ?? (await read('200.html'));
	let reply = { status: file ? 200 : 404, headers: {}, body: found.body, delay: 0 };
	if (isCore(path)) reply = { ...reply, ...coreResponse(found.body, ++coreRequests) };
	await new Promise((resolve) => setTimeout(resolve, reply.delay));
	response.writeHead(reply.status, { 'content-type': TYPES[extname(found.name)] ?? 'application/octet-stream', ...reply.headers });
	response.end(reply.body);
});

const encode = (data) => Buffer.from(JSON.stringify(data)).toString('base64url');
const CHAT = {
	v: 1, chatName: 'Shared <chat>', characterId: 'pk:id', characterName: 'Aria', characterImageUrl: null, userName: 'Jim',
	messages: [
		{ role: 'character', content: 'Hello from Go', created_at: 1767225600000 },
		{ role: 'user', content: 'ünïcödé 👋 日本語', created_at: 1767225601000 }
	]
};

// Key pair from the BIP-340 test vectors.
const NSEC = 'nsec1kls4zc52a54x40m3tzqfea8nca3ww9s08z6d5448snvsg5vselhsjv8uxn';
const CARD = { spec: 'chara_card_v2', spec_version: '2.0', data: { name: 'Növa 👋', description: 'From a card', tags: [], first_mes: 'Hi' } };

function cardPng(card) {
	const chunk = (type, data) => {
		const body = Buffer.concat([Buffer.from(type), data]);
		const out = Buffer.alloc(body.length + 8);
		out.writeUInt32BE(data.length);
		body.copy(out, 4);
		out.writeUInt32BE(crc32(body), body.length + 4);
		return out;
	};
	const text = `chara\0${Buffer.from(JSON.stringify(card)).toString('base64')}`;
	return Buffer.concat([
		Buffer.from('89504e470d0a1a0a', 'hex'),
		chunk('IHDR', Buffer.from('00000001000000010800000000', 'hex')),
		chunk('IDAT', deflateSync(Buffer.from([0, 0]))),
		chunk('tEXt', Buffer.from(text)),
		chunk('IEND', Buffer.alloc(0))
	]);
}

let origin;
before(async () => {
	await new Promise((resolve) => server.listen(0, '127.0.0.1', resolve));
	origin = `http://127.0.0.1:${server.address().port}${BASE}`;
});
after(() => server.close());

for (const engine of ENGINES) {
	describe(engine, () => {
		let browser, context, page, errors;

		before(async () => {
			browser = await playwright[engine].launch({ executablePath: process.env[`E2E_${engine.toUpperCase()}`] });
		});
		after(() => browser?.close());
		beforeEach(async () => {
			await context?.close();
			context = await browser.newContext();
			// Tests must not reach relays or any other real server.
			// Only http(s): WebKit also routes its internal blob: reads through here.
			await context.route((url) => url.protocol.startsWith('http') && url.hostname !== '127.0.0.1', (route) => route.abort());
			await context.routeWebSocket(/.*/, () => {});
			page = await context.newPage();
			errors = [];
			page.on('pageerror', (error) => errors.push(error.message));
			coreRequests = 0;
			coreResponse = () => ({});
		});

		const openShared = (data = CHAT) => page.goto(`${origin}/shared?d=${typeof data === 'string' ? data : encode(data)}`);
		const spinner = () => page.locator('.core-pending');
		const seen = (text) => page.getByText(text, { exact: true }).waitFor({ timeout: 20_000 });

		it('opens a share link', async () => {
			await openShared();
			await seen('Hello from Go');
			await seen('ünïcödé 👋 日本語');
			await seen('Shared <chat>');
			assert.equal(coreRequests, 1);
			assert.deepEqual(errors, []);
		});

		it('shows a spinner while a slow download runs', async () => {
			coreResponse = () => ({ delay: 2500 });
			await openShared();
			await spinner().waitFor({ state: 'visible' });
			assert.equal(await page.getByText('Hello from Go').count(), 0);
			await seen('Hello from Go');
			assert.equal(await spinner().count(), 0);
		});

		it('preloads on the landing page without blocking it', async () => {
			coreResponse = () => ({ delay: 2000 });
			await page.goto(`${origin}/`);
			await page.locator('h1').first().waitFor({ timeout: 1500 });
			for (let i = 0; i < 40 && coreRequests === 0; i++) await page.waitForTimeout(50);
			assert.equal(coreRequests, 1);
			assert.equal(await spinner().count(), 0);
			assert.deepEqual(errors, []);
		});

		it('offers a retry when the download fails, and recovers', async () => {
			coreResponse = (_, attempt) => (attempt <= 3 ? { status: 503, body: 'down' } : {});
			await openShared();
			await page.getByRole('button', { name: 'Retry' }).click({ timeout: 20_000 });
			await seen('Hello from Go');
			assert.equal(coreRequests, 4);
		});

		it('recovers from a brief failure without showing an error', async () => {
			coreResponse = (_, attempt) => (attempt === 1 ? { status: 503, body: 'down' } : {});
			await openShared();
			await seen('Hello from Go');
			assert.equal(coreRequests, 2);
		});

		for (const [name, damage] of [
			['truncated', (body) => body.subarray(0, body.length / 2)],
			['not WASM', () => Buffer.from('<!doctype html>')]
		]) {
			it(`offers a retry when the file is ${name}`, async () => {
				coreResponse = (body) => ({ body: damage(body) });
				await openShared();
				await page.getByRole('button', { name: 'Retry' }).waitFor({ timeout: 20_000 });
			});
		}

		it('works when the host labels the file as gzip-encoded', async () => {
			coreResponse = () => ({ headers: { 'content-encoding': 'gzip' } });
			await openShared();
			await seen('Hello from Go');
		});

		it('works when the host already unpacked the file', async () => {
			coreResponse = (body) => ({ body: gunzipSync(body) });
			await openShared();
			await seen('Hello from Go');
		});

		it('rejects bad links', async () => {
			for (const data of ['', '%25%25', encode({ foo: 1 }), encode({ ...CHAT, v: 2 })]) {
				await openShared(data);
				await page.getByText("This link doesn't contain a valid shared conversation.").waitFor();
			}
		});

		for (const [name, mimeType, buffer] of [
			['card.png', 'image/png', cardPng(CARD)],
			['card.json', 'application/json', Buffer.from(JSON.stringify(CARD))]
		]) {
			it(`imports ${name} while the core is still loading`, async () => {
				coreResponse = () => ({ delay: 1500 });
				await page.goto(`${origin}/characters/new`);
				await page.getByRole('button', { name: 'Import character' }).first().click();
				const dialog = page.locator('dialog[open]');
				await dialog.locator('input[type=file]').setInputFiles({ name, mimeType, buffer });
				await dialog.getByRole('button', { name: 'Import character' }).click();
				await dialog.getByRole('button', { name: 'Importing…' }).waitFor();
				await dialog.waitFor({ state: 'hidden', timeout: 20_000 });
				const values = await page.locator('input, textarea').evaluateAll((fields) => fields.map((field) => field.value));
				assert.ok(values.includes('Növa 👋') && values.includes('From a card'), JSON.stringify(values));
				assert.deepEqual(errors, []);
			});
		}

		it('explains why an import failed', async () => {
			await page.goto(`${origin}/characters/new`);
			const importFile = async (buffer) => {
				await page.locator('dialog input[type=file]').setInputFiles({ name: 'a.png', mimeType: 'image/png', buffer });
				await page.locator('dialog[open]').getByRole('button', { name: 'Import character' }).click();
			};
			await page.getByRole('button', { name: 'Import character' }).first().click();
			await importFile(Buffer.from('nope'));
			await page.getByText('No embedded character card found in this PNG.').waitFor({ timeout: 20_000 });
		});

		it('shows a readable error when an import needs a core that cannot load', async () => {
			coreResponse = () => ({ status: 503, body: 'down' });
			await page.goto(`${origin}/characters/new`);
			await page.getByRole('button', { name: 'Import character' }).first().click();
			await page.locator('dialog input[type=file]').setInputFiles({ name: 'a.png', mimeType: 'image/png', buffer: cardPng(CARD) });
			await page.locator('dialog[open]').getByRole('button', { name: 'Import character' }).click();
			await page.getByText("Couldn't load a required part of the app.").waitFor({ timeout: 20_000 });
		});

		it('logs in with a key and downloads a matching backup', async () => {
			await page.goto(`${origin}/characters`);
			await page.getByRole('button', { name: 'Settings' }).click();
			await page.locator('dialog[open]').getByText('Account', { exact: true }).first().click();
			await page.getByRole('button', { name: 'Log in' }).click();
			await page.getByLabel('Private key').fill(` ${NSEC}\n`);
			await page.getByRole('button', { name: 'Log in' }).click();
			const [download] = await Promise.all([
				page.waitForEvent('download', { timeout: 40_000 }),
				page.getByRole('button', { name: 'Download backup' }).first().click({ timeout: 40_000 })
			]);
			const backup = JSON.parse(await readFile(await download.path(), 'utf8'));
			assert.equal(backup.version, 2);
			assert.equal(backup.nsec, NSEC);
		});

		it('handles many calls and large inputs', async () => {
			await openShared();
			await seen('Hello from Go');
			const workerPath = await page.evaluate(async () => {
				const entries = performance.getEntriesByType('resource').map((entry) => entry.name);
				return entries.find((name) => /workers\/worker-/.test(name));
			});
			const source = workerPath ?? page.workers()[0].url();
			const result = await page.evaluate(async (url) => {
				const worker = new Worker(url, { type: 'module' });
				await new Promise((resolve, reject) => {
					worker.onmessage = ({ data }) => (data.type === 'ready' ? resolve() : reject(new Error(data.message)));
				});
				let id = 0;
				const run = (operation, input) => new Promise((resolve) => {
					const mine = id++;
					worker.addEventListener('message', ({ data }) => data.id === mine && resolve(data));
					worker.postMessage({ id: mine, operation, input: JSON.stringify(input) });
				});
				const chat = (n, size) => ({ v: 1, chatName: `c${n}`, characterId: '', characterName: 'A', characterImageUrl: null, userName: null, messages: [{ role: 'user', content: 'é'.repeat(size), created_at: n }] });
				const roundTrip = async (n, size) => {
					const { output } = await run('share.encode', chat(n, size));
					const decoded = JSON.parse((await run('share.decode', JSON.parse(output))).output);
					return decoded.chatName === `c${n}` && decoded.messages[0].content.length === size;
				};
				const small = await Promise.all(Array.from({ length: 300 }, (_, n) => roundTrip(n, 10)));
				const large = [];
				for (let n = 0; n < 5; n++) large.push(await roundTrip(n, 5_000_000));
				const failure = await run('nope', 1);
				const still = await roundTrip(1, 1);
				worker.terminate();
				return { small: small.every(Boolean), large: large.every(Boolean), error: failure.error, still };
			}, source);
			assert.deepEqual(result, { small: true, large: true, error: 'unknown operation "nope"', still: true });
		});
	});
}
