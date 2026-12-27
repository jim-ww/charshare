import assert from 'node:assert/strict';
import { createServer } from 'node:http';
import { it } from 'node:test';
import { core, inEachBrowser, origin } from './setup.mjs';

const CHARACTER = {
	id: 'pk:id', version: 1, name: 'Aria', media: [], description: '', personality: '', scenario: '', tags: [], nsfw: false,
	language: 'en', system_prompt: '', first_message: '', alternate_greetings: [], example_dialogues: [],
	comments_enabled: false, slideshow_enabled: false, forked_from: null, author: 'pk', created_at: 1, updated_at: 1,
	deleted: false, deleted_at: null
};
const CHARACTERS = { 'pk:id': { id: 'pk:id', published: false, character: CHARACTER } };
// Surrounding spaces must survive every dialog.
const PASSPHRASE = ' pässword 👋 ';
const chat = (id, name, content = 'Hi') => ({
	id, name, character_id: 'pk:id', persona_id: null, root_id: 'm', active_child: {}, created_at: 1767225600000, draft: '',
	image_index: 0, backgrounds: [], active_background: null, tts_provider: { provider: 'local' }, tts_voice_id: 'f1',
	tts_pitch: 1, tts_speed: 1, editing_message_id: null, editing_draft: '',
	messages: [{ id: 'm', parent_id: null, role: 'user', content, created_at: 1, updated_at: 1 }]
});

inEachBrowser((t) => {
	/** Fills IndexedDB the way versions before the Go core did. */
	async function seed(documents, passphrase) {
		await t.page.goto(`${origin}/logo.png`); // same origin, but doesn't start the app
		await t.page.evaluate(async ({ documents, passphrase }) => {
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
			for (const [name, value] of Object.entries(documents)) transaction.objectStore('keyval').put(value, name);
			await new Promise((resolve) => (transaction.oncomplete = resolve));
			database.close();
		}, { documents, passphrase });
	}

	const stored = () => t.page.evaluate(async () => {
		const database = await new Promise((resolve) => {
			const request = indexedDB.open('keyval-store');
			request.onsuccess = () => resolve(request.result);
		});
		const store = database.transaction('keyval').objectStore('keyval');
		const read = (request) => new Promise((resolve) => (request.onsuccess = () => resolve(request.result)));
		const [keys, values] = await Promise.all([read(store.getAllKeys()), read(store.getAll())]);
		database.close();
		return Object.fromEntries(keys.map((key, i) => [key, values[i]]));
	});
	const seen = (text) => t.page.getByText(text).first().waitFor({ timeout: 20_000 });
	const button = (name) => t.page.getByRole('button', { name, exact: true });
	const openSettings = async (tab) => {
		await button('Settings').click({ timeout: 20_000 });
		await t.page.locator('dialog[open]').getByText(tab, { exact: true }).first().click();
	};

	it('reads data saved by earlier versions', async () => {
		await seed({ 'charshare:chats': { a: chat('a', 'Old chat 👋') } });
		await t.page.goto(`${origin}/chats`);
		await seen('Old chat 👋');
		assert.deepEqual((await stored())['charshare:chats'].a, chat('a', 'Old chat 👋'));
		assert.deepEqual(t.errors, []);
	});

	it('unlocks data encrypted by earlier versions', async () => {
		await seed({ 'charshare:chats': { a: chat('a', 'Secret chat') } }, PASSPHRASE);
		await t.page.goto(`${origin}/chats`);
		await t.page.getByPlaceholder('Passphrase').fill('wrong');
		await button('Unlock').click();
		await seen('Incorrect passphrase.');
		assert.equal(await t.page.getByText('Secret chat').count(), 0);
		await t.page.getByPlaceholder('Passphrase').fill(PASSPHRASE);
		await button('Unlock').click();
		await seen('Secret chat');
	});

	it('encrypts, unlocks after a restart, and decrypts', async () => {
		await seed({ 'charshare:chats': { a: chat('a', 'My chat') } });
		await t.page.goto(`${origin}/chats`);
		await seen('My chat');
		await openSettings('Data');
		await button('Encrypt local data').click();
		await t.page.locator('dialog[open] input[type=password]').first().fill(PASSPHRASE);
		await t.page.locator('dialog[open] form button[type=submit]:enabled').click();
		await seen('Local data is now encrypted.');
		const encrypted = await stored();
		for (const [key, value] of Object.entries(encrypted)) {
			if (key !== 'charshare:encryption-meta') assert.deepEqual(Object.keys(value).sort(), ['data', 'iv'], key);
		}
		await t.page.reload();
		await t.page.getByPlaceholder('Passphrase').fill(PASSPHRASE);
		await button('Unlock').click();
		await seen('My chat');
		await openSettings('Data');
		await button('Disable encryption').click();
		await t.page.locator('dialog[open] input[type=password]:visible').fill(PASSPHRASE);
		await t.page.locator('dialog[open] form button[type=submit]:enabled').click();
		await seen('Encryption disabled');
		const decrypted = await stored();
		assert.equal(decrypted['charshare:chats'].a.name, 'My chat');
		assert.equal(decrypted['charshare:encryption-meta'], undefined);
	});

	it('keeps changes made right before a reload, or asks before leaving', async () => {
		let asked = false;
		t.page.on('dialog', async (dialog) => {
			asked = dialog.type() === 'beforeunload';
			await dialog.dismiss();
		});
		await t.page.goto(`${origin}/chats`);
		await openSettings('General');
		await t.page.locator('dialog[open] [aria-haspopup=listbox]').first().click();
		await t.page.getByRole('option', { name: 'light' }).click();
		await t.page.reload({ timeout: 5000 }).catch((error) => assert.ok(asked, error));
		if (process.env.E2E_VERBOSE) console.log('# asked before leaving:', asked);
		if (asked) {
			await t.page.waitForTimeout(500);
			asked = false;
			await t.page.reload();
			assert.equal(asked, false);
		}
		await t.page.waitForFunction(() => document.documentElement.dataset.theme === 'light', null, { timeout: 20_000 });
	});

	it('sends a message, streams the reply, and keeps both', async () => {
		await seed({
			'charshare:chats': { a: chat('a', 'My chat') },
			'charshare:my-characters': CHARACTERS
		});
		let sent;
		await t.context.route('http://localhost:11434/**', (route) => {
			const headers = { 'access-control-allow-origin': '*', 'access-control-allow-headers': '*' };
			if (route.request().method() === 'OPTIONS') return route.fulfill({ status: 204, headers });
			sent = route.request().postDataJSON();
			const lines = ['Hello ', 'there 👋'].map((content) => JSON.stringify({ message: { content }, done: false }));
			return route.fulfill({ headers, body: [...lines, '{"done":true,"done_reason":"stop"}', ''].join('\n') });
		});
		await t.page.goto(`${origin}/chats/a`);
		await t.page.locator('textarea').last().fill('How are you?', { timeout: 20_000 });
		await t.page.locator('textarea').last().press('Enter');
		await seen('Hello there 👋');
		assert.deepEqual(sent.messages.slice(1).map((message) => message.content), ['Hi', 'How are you?']);
		await t.page.locator('textarea').last().fill('unsent');
		await t.page.waitForTimeout(700);
		await t.page.reload();
		await seen('Hello there 👋');
		await seen('How are you?');
		assert.equal(await t.page.locator('textarea').last().inputValue(), 'unsent');
		assert.deepEqual(t.errors, []);
	});

	it('shows a reply while it arrives, and keeps it when stopped', async () => {
		let closed = false;
		const model = createServer((request, response) => {
			response.writeHead(200, { 'access-control-allow-origin': '*', 'access-control-allow-headers': '*' });
			if (request.method === 'OPTIONS') return response.end();
			response.write('{"message":{"content":"Once upon"}}\n');
			response.on('close', () => (closed = true));
		});
		await new Promise((resolve) => model.listen(0, '127.0.0.1', resolve));
		try {
			const provider = { provider: 'ollama', baseUrl: `http://127.0.0.1:${model.address().port}`, model: 'm' };
			await seed({ 'charshare:chats': { a: chat('a', 'My chat') }, 'charshare:my-characters': CHARACTERS, 'charshare:preferences': { provider } });
			await t.page.goto(`${origin}/chats/a`);
			await t.page.getByText(/^\d+ \/ 4\.1k tokens$/).waitFor({ timeout: 20_000 });
			await t.page.locator('textarea').last().fill('Tell me a story');
			await t.page.locator('textarea').last().press('Enter');
			await seen('Once upon');
			assert.equal(closed, false);
			await button('Stop').click();
			await button('Send').waitFor();
			await t.page.waitForTimeout(300);
			// Playwright's request interception keeps Firefox's open.
			if (t.engine !== 'firefox') assert.equal(closed, true);
			await t.page.reload();
			await seen('Once upon');
			assert.deepEqual(t.errors, []);
		} finally {
			model.closeAllConnections();
			model.close();
		}
	});

	it('shows an error instead of an empty app when the core cannot load', async () => {
		await seed({ 'charshare:chats': { a: chat('a', 'Old chat') } });
		core.respond = (_, attempt) => (attempt <= 3 ? { status: 503, body: 'down' } : {});
		await t.page.goto(`${origin}/chats`);
		await button('Retry').click({ timeout: 20_000 });
		await seen('Old chat');
	});

	it('opens and saves large encrypted data quickly', async () => {
		const chats = Object.fromEntries(Array.from({ length: 20 }, (_, i) => [`c${i}`, { ...chat(`c${i}`, `Chat ${i}`, 'é'.repeat(250_000)), character_id: `pk:${i}` }]));
		await seed({ 'charshare:chats': chats }, PASSPHRASE);
		await t.page.goto(`${origin}/chats`);
		await t.page.getByPlaceholder('Passphrase').fill(PASSPHRASE);
		const start = Date.now();
		await button('Unlock').click();
		await seen('Chat 19');
		console.log(`# 10 MB unlocked and shown in ${Date.now() - start} ms`);
		assert.ok(Date.now() - start < 10_000);
	});
});
