import assert from 'node:assert/strict';
import { readFile } from 'node:fs/promises';
import { it } from 'node:test';
import { crc32, deflateSync, gunzipSync } from 'node:zlib';
import { core, inEachBrowser, origin } from './setup.mjs';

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

inEachBrowser((t) => {
	const openShared = (data = CHAT) => t.page.goto(`${origin}/shared?d=${typeof data === 'string' ? data : encode(data)}`);
	const spinner = () => t.page.locator('.core-pending');
	const seen = (text) => t.page.getByText(text, { exact: true }).waitFor({ timeout: 20_000 });

	it('opens a share link', async () => {
		await openShared();
		await seen('Hello from Go');
		await seen('ünïcödé 👋 日本語');
		await seen('Shared <chat>');
		assert.equal(core.requests, 1);
		assert.deepEqual(t.errors, []);
	});

	it('shows a spinner while a slow download runs', async () => {
		core.respond = () => ({ delay: 2500 });
		await openShared();
		await spinner().waitFor({ state: 'visible' });
		assert.equal(await t.page.getByText('Hello from Go').count(), 0);
		await seen('Hello from Go');
		assert.equal(await spinner().count(), 0);
	});

	it('preloads on the landing page without blocking it', async () => {
		core.respond = () => ({ delay: 2000 });
		await t.page.goto(`${origin}/`);
		await t.page.locator('h1').first().waitFor({ timeout: 1500 });
		for (let i = 0; i < 40 && core.requests === 0; i++) await t.page.waitForTimeout(50);
		assert.equal(core.requests, 1);
		assert.equal(await spinner().count(), 0);
		assert.deepEqual(t.errors, []);
	});

	it('offers a retry when the download fails, and recovers', async () => {
		core.respond = (_, attempt) => (attempt <= 3 ? { status: 503, body: 'down' } : {});
		await openShared();
		await t.page.getByRole('button', { name: 'Retry' }).click({ timeout: 20_000 });
		await seen('Hello from Go');
		assert.equal(core.requests, 4);
	});

	it('recovers from a brief failure without showing an error', async () => {
		core.respond = (_, attempt) => (attempt === 1 ? { status: 503, body: 'down' } : {});
		await openShared();
		await seen('Hello from Go');
		assert.equal(core.requests, 2);
	});

	for (const [name, damage] of [
		['truncated', (body) => body.subarray(0, body.length / 2)],
		['not WASM', () => Buffer.from('<!doctype html>')]
	]) {
		it(`offers a retry when the file is ${name}`, async () => {
			core.respond = (body) => ({ body: damage(body) });
			await openShared();
			await t.page.getByRole('button', { name: 'Retry' }).waitFor({ timeout: 20_000 });
		});
	}

	it('works when the host labels the file as gzip-encoded', async () => {
		core.respond = () => ({ headers: { 'content-encoding': 'gzip' } });
		await openShared();
		await seen('Hello from Go');
	});

	it('works when the host already unpacked the file', async () => {
		core.respond = (body) => ({ body: gunzipSync(body) });
		await openShared();
		await seen('Hello from Go');
	});

	it('rejects bad links', async () => {
		for (const data of ['', '%25%25', encode({ foo: 1 }), encode({ ...CHAT, v: 2 })]) {
			await openShared(data);
			await t.page.getByText("This link doesn't contain a valid shared conversation.").waitFor();
		}
	});

	for (const [name, mimeType, buffer] of [
		['card.png', 'image/png', cardPng(CARD)],
		['card.json', 'application/json', Buffer.from(JSON.stringify(CARD))]
	]) {
		it(`imports ${name}`, async () => {
			await t.page.goto(`${origin}/characters/new`);
			await t.page.getByRole('button', { name: 'Import character' }).first().click();
			const dialog = t.page.locator('dialog[open]');
			await dialog.locator('input[type=file]').setInputFiles({ name, mimeType, buffer });
			await dialog.getByRole('button', { name: 'Import character' }).click();
			await dialog.waitFor({ state: 'hidden', timeout: 20_000 });
			const values = await t.page.locator('input, textarea').evaluateAll((fields) => fields.map((field) => field.value));
			assert.ok(values.includes('Növa 👋') && values.includes('From a card'), JSON.stringify(values));
			assert.deepEqual(t.errors, []);
		});
	}

	it('explains why an import failed', async () => {
		await t.page.goto(`${origin}/characters/new`);
		const importFile = async (buffer) => {
			await t.page.locator('dialog input[type=file]').setInputFiles({ name: 'a.png', mimeType: 'image/png', buffer });
			await t.page.locator('dialog[open]').getByRole('button', { name: 'Import character' }).click();
		};
		await t.page.getByRole('button', { name: 'Import character' }).first().click();
		await importFile(Buffer.from('nope'));
		await t.page.getByText('This file is neither JSON nor a PNG character card.').waitFor({ timeout: 20_000 });
	});

	it('logs in with a key and downloads a matching backup', async () => {
		await t.page.goto(`${origin}/characters`);
		await t.page.getByRole('button', { name: 'Settings' }).click();
		await t.page.locator('dialog[open]').getByText('Account', { exact: true }).first().click();
		await t.page.getByRole('button', { name: 'Log in' }).click();
		await t.page.getByLabel('Private key').fill(` ${NSEC}\n`);
		await t.page.getByRole('button', { name: 'Log in' }).click();
		const [download] = await Promise.all([
			t.page.waitForEvent('download', { timeout: 40_000 }),
			t.page.getByRole('button', { name: 'Download backup' }).first().click({ timeout: 40_000 })
		]);
		const backup = JSON.parse(await readFile(await download.path(), 'utf8'));
		assert.equal(backup.version, 2);
		assert.equal(backup.nsec, NSEC);
	});

	it('handles many calls and large inputs', async () => {
		await openShared();
		await seen('Hello from Go');
		const workerPath = await t.page.evaluate(async () => {
			const entries = performance.getEntriesByType('resource').map((entry) => entry.name);
			return entries.find((name) => /workers\/worker-/.test(name));
		});
		const source = workerPath ?? t.page.workers()[0].url();
		const result = await t.page.evaluate(async (url) => {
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
