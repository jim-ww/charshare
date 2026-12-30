import assert from 'node:assert/strict';
import { readFile } from 'node:fs/promises';
import { createServer } from 'node:http';
import { it } from 'node:test';
import { getPublicKey } from 'nostr-tools/pure';
import { CHARACTER, callCore, core, inEachBrowser, origin, seedPage } from './setup.mjs';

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
	const seed = (documents, passphrase) => seedPage(t.page, documents, passphrase);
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
	const savedChats = async (passphrase) => {
		const [, { chats, damaged }] = await callCore(t.page, ['storage.unlock', passphrase ?? ''], ['chats.list']);
		assert.deepEqual(damaged ?? [], []);
		return chats;
	};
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
		assert.deepEqual(await savedChats(), [chat('a', 'Old chat 👋')]);
		assert.equal('charshare:chats' in (await stored()), false);
		assert.deepEqual(t.errors, []);
	});

	it('unlocks data encrypted by earlier versions', async () => {
		await seed({ 'charshare:chats': { a: chat('a', 'Secret chat') } }, PASSPHRASE);
		await t.page.goto(`${origin}/chats`);
		await t.page.getByPlaceholder('Passphrase').fill('wrong');
		await button('Unlock').click();
		await seen('That passphrase is wrong.');
		assert.equal(await t.page.getByPlaceholder('Passphrase').inputValue(), '');
		assert.equal(await t.page.getByText('Secret chat').count(), 0);
		await t.page.getByPlaceholder('Passphrase').fill(PASSPHRASE);
		await button('Unlock').click();
		await seen('Secret chat');
		assert.deepEqual(await savedChats(PASSPHRASE), [chat('a', 'Secret chat')]);
	});

	it('encrypts, unlocks after a restart, and decrypts', async () => {
		await seed({ 'charshare:chats': { a: chat('a', 'My chat') } });
		await t.page.goto(`${origin}/chats`);
		await seen('My chat');
		await openSettings('Data');
		await button('Encrypt local data').click();
		await t.page.locator('dialog[open]').getByPlaceholder('Enter a new passphrase').fill(PASSPHRASE);
		const repeated = t.page.locator('dialog[open]').getByPlaceholder('Enter the new passphrase again');
		await repeated.fill('typo');
		await t.page.locator('dialog[open] form button[type=submit]:enabled').click();
		await seen('The new passphrases are not the same.');
		assert.equal((await stored())['charshare:encryption-meta'], undefined);
		await repeated.fill(PASSPHRASE);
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
		assert.deepEqual(await savedChats(), [chat('a', 'My chat')]);
		assert.equal(decrypted['charshare:encryption-meta'], undefined);
	});

	it('imports what the user chooses from a backup, and stays in the settings', async () => {
		const account = (key, name) => ({
			'charshare:keyring': { publicKey: getPublicKey(Buffer.from(key, 'hex')), secretKey: key },
			'charshare:account-registered': true,
			'charshare:own-profile': { id: getPublicKey(Buffer.from(key, 'hex')), username: name, description: '', created_at: 1, updated_at: 1, deleted: false, deleted_at: null }
		});
		await seed({ ...account('01'.repeat(32), 'first'), 'charshare:chats': { a: chat('a', 'My chat') }, 'charshare:preferences': { theme: 'nord' } });
		await t.page.goto(`${origin}/chats`);
		await openSettings('Data');
		const saved = t.page.waitForEvent('download');
		await button('Download').click();
		const buffer = await readFile(await (await saved).path());

		await seed({ ...account('02'.repeat(32), 'second'), 'charshare:chats': {}, 'charshare:preferences': { theme: 'dark' } });
		await t.page.goto(`${origin}/chats`);
		await openSettings('Data');
		const choose = () => t.page.locator('dialog[open] input[type=file]').setInputFiles({ name: 'backup.zip', mimeType: 'application/zip', buffer });
		const box = (name) => t.page.locator('dialog[open]').getByRole('checkbox', { name });
		await choose();
		await seen('It replaces the one you use now, second');
		assert.equal(await box(/^Account: first/).isChecked(), false);
		assert.equal(await box('Chats (1)').isChecked(), true);
		await button('Cancel').click();
		await t.page.waitForTimeout(300);
		assert.deepEqual(await savedChats(), []);
		await choose();
		await seen('It replaces the one you use now, second');
		await box(/^Preferences/).last().uncheck(); // the first is for exporting
		await button('Import').click();
		await seen(/^Imported/);
		const after = await stored();
		assert.deepEqual(await savedChats(), [chat('a', 'My chat')]);
		assert.equal(after['charshare:keyring'].secretKey, '02'.repeat(32));
		assert.equal(after['charshare:preferences'].theme, 'dark');
	});

	it('erases everything here, also for other tabs', async () => {
		const secretKey = '01'.repeat(32);
		const id = getPublicKey(Buffer.from(secretKey, 'hex'));
		await seed({
			'charshare:keyring': { publicKey: id, secretKey }, 'charshare:account-registered': true,
			'charshare:own-profile': { id, username: 'first', description: '', created_at: 1, updated_at: 1, deleted: false, deleted_at: null },
			'charshare:chats': { a: chat('a', 'My chat') }, unrelated: 1
		}, PASSPHRASE);
		const unlocked = async (page) => {
			await page.goto(`${origin}/chats`);
			await page.getByPlaceholder('Passphrase').fill(PASSPHRASE);
			await page.getByRole('button', { name: 'Unlock' }).click();
			await page.getByText('My chat').first().waitFor();
		};
		const other = await t.context.newPage();
		await unlocked(other);
		await unlocked(t.page);
		const images = (page) => page.evaluate(async () => {
			const database = await new Promise((resolve) => {
				const request = indexedDB.open('charshare-media-backup');
				request.onupgradeneeded = () => request.result.createObjectStore('media');
				request.onsuccess = () => resolve(request.result);
			});
			const store = database.transaction('media', 'readwrite').objectStore('media');
			const count = await new Promise((resolve) => (store.count().onsuccess = (event) => resolve(event.target.result)));
			store.put(new Blob(['x']), 'https://example.com/x.png');
			await new Promise((resolve) => (store.transaction.oncomplete = resolve));
			database.close();
			return count;
		});
		assert.equal(await images(t.page), 0);
		await t.page.evaluate(async () => {
			await (await caches.open('transformers-cache')).put('/voice', new Response('x'));
			localStorage.setItem('charshare:a', '1');
			localStorage.setItem('other', '1');
		});

		await openSettings('Data');
		await button('Erase everything').click();
		const dialog = t.page.locator('dialog[open]').last();
		const confirm = dialog.locator('.modal-action').getByRole('button', { name: 'Erase everything' });
		assert.equal(await confirm.isEnabled(), false);
		const saved = t.page.waitForEvent('download');
		await dialog.getByRole('button', { name: 'Back up current account' }).click();
		assert.match(await readFile(await (await saved).path(), 'utf8'), /nsec1/);
		await dialog.getByLabel(/^Type erase/).fill('Erase');
		await confirm.click();
		await t.page.waitForURL(`${origin}/`);
		await other.getByText(/^Select a conversation/).first().waitFor();
		await t.page.waitForTimeout(500);

		// The apps have started again, and saved a new guest at most.
		const after = await stored();
		assert.equal(after['charshare:encryption-meta'], undefined);
		assert.ok('unrelated' in after);
		assert.ok(!JSON.stringify(after).includes(secretKey));
		assert.equal(await images(t.page), 0);
		assert.deepEqual(await t.page.evaluate(async () => [await caches.has('transformers-cache'), Object.keys(localStorage)]), [false, ['other']]);
		assert.deepEqual(Object.keys(after).filter((key) => key.startsWith('charshare:chat')), []);
		assert.deepEqual(t.errors, []);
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

	it('keeps the changes that two tabs make to a chat at the same moment', async () => {
		await seed({ 'charshare:chats': { a: chat('a', 'My chat') } });
		await callCore(t.page, ['chats.summaries']);
		const other = await t.context.newPage();
		await other.goto(`${origin}/logo.png`);
		const add = (name) => Array.from({ length: 25 }, (_, i) => ['chats.addMessage', { chatId: 'a', role: 'user', content: `${name} ${i}` }]);
		const results = await Promise.all([callCore(t.page, ...add('one')), callCore(other, ...add('two'))]);
		const failed = results.flat().filter((result) => typeof result === 'string');
		const added = results.flat().flatMap((result) => result.message?.content ?? []);
		assert.ok(failed.every((error) => /try again/.test(error)), failed.join());
		assert.equal(added.length + failed.length, 50);
		assert.ok(added.length > 40, `only ${added.length} saved`);
		const [saved] = await savedChats();
		assert.deepEqual(saved.messages.map(({ content }) => content).sort(), ['Hi', ...added].sort());
	});

	it('takes over what an older version that is still open saves', async () => {
		await seed({ 'charshare:chats': { a: chat('a', 'My chat') } });
		await t.page.goto(`${origin}/chats`);
		await seen('My chat');
		await t.page.evaluate(async (chats) => {
			const database = await new Promise((resolve) => {
				const request = indexedDB.open('keyval-store');
				request.onsuccess = () => resolve(request.result);
			});
			const transaction = database.transaction('keyval', 'readwrite');
			transaction.objectStore('keyval').put(chats, 'charshare:chats');
			await new Promise((resolve) => (transaction.oncomplete = resolve));
			database.close();
		}, { b: chat('b', 'Added by the older one') });
		await t.page.reload();
		await seen('My chat');
		assert.deepEqual((await savedChats()).map(({ name }) => name).sort(), ['Added by the older one', 'My chat']);
		assert.equal('charshare:chats' in (await stored()), false);
	});

	it('shows why a chat cannot be opened, and keeps the others', async () => {
		const damaged = { ...chat('b', 'Broken chat'), messages: Array.from({ length: 200 }, (_, i) => ({
			id: `m${i}`, parent_id: i ? `m${i - 1}` : null, role: 'user', content: 'x'.repeat(2000), created_at: i, updated_at: i
		})), root_id: 'm0' };
		await seed({ 'charshare:chats': { a: chat('a', 'My chat', 'Still here'), b: damaged }, 'charshare:my-characters': CHARACTERS });
		await callCore(t.page, ['chats.summaries']);
		await t.page.evaluate(async () => {
			const database = await new Promise((resolve) => {
				const request = indexedDB.open('keyval-store');
				request.onsuccess = () => resolve(request.result);
			});
			const store = database.transaction('keyval', 'readwrite').objectStore('keyval');
			const keys = await new Promise((resolve) => (store.getAllKeys().onsuccess = ({ target }) => resolve(target.result)));
			store.delete(keys.find((key) => /^charshare:chat-[^-]+-/.test(key)));
			await new Promise((resolve) => (store.transaction.oncomplete = resolve));
			database.close();
		});
		await t.page.goto(`${origin}/chats/b`);
		const error = t.page.getByRole('alert');
		await error.waitFor({ timeout: 20_000 });
		assert.match(await error.innerText(), /\w/);
		assert.doesNotMatch(await error.innerText(), /not found/);
		await t.page.goto(`${origin}/chats/a`);
		await seen('Still here');
		assert.equal((await stored())['charshare:chats'], undefined);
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
