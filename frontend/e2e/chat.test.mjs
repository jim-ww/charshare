import assert from 'node:assert/strict';
import { createServer } from 'node:http';
import { beforeEach, describe, it } from 'node:test';
import { CHARACTER, inEachBrowser, origin, seedPage } from './setup.mjs';

const CHARACTERS = { 'pk:id': { id: 'pk:id', published: false, character: CHARACTER } };
const CHAT = {
	id: 'a', character_id: 'pk:id', name: 'My chat', root_id: 'm1', active_child: {}, draft: '',
	messages: [{ id: 'm1', role: 'character', content: 'Hi', parent_id: null, created_at: 1, updated_at: 1 }],
	created_at: 1, updated_at: 1
};

inEachBrowser((t) => {
	const button = (name) => t.page.getByRole('button', { name, exact: true });
	const seen = (text) => t.page.getByText(text).first().waitFor({ timeout: 20_000 });
	const box = () => t.page.getByPlaceholder(/^Message…/);

	/** Stands in for Ollama while `reply` is set. */
	const model = { reply: null, requests: [] };

	beforeEach(async () => {
		Object.assign(model, { reply: null, requests: [] });
		await t.context.route('http://localhost:11434/**', (route) => {
			if (!model.reply) return route.abort();
			const headers = { 'access-control-allow-origin': '*', 'access-control-allow-headers': '*' };
			if (route.request().method() === 'OPTIONS') return route.fulfill({ status: 204, headers });
			model.requests.push(route.request().postDataJSON());
			return route.fulfill({ headers, ...model.reply });
		});
		await seedPage(t.page, { 'charshare:chats': { a: CHAT }, 'charshare:my-characters': CHARACTERS });
		await t.page.goto(`${origin}/chats/a`);
		await box().waitFor({ timeout: 20_000 });
	});

	const says = (content) => ({ body: `${JSON.stringify({ message: { content }, done: false })}\n{"done":true,"done_reason":"stop"}\n` });

	it('explains that there is no AI, and gets a reply to the same message later', async () => {
		await box().fill('How are you?');
		await box().press('Enter');
		await seen(/couldn't reach Ollama at http:\/\/localhost:11434/);
		assert.equal(await box().inputValue(), '');
		await button('Open AI settings').click();
		await t.page.getByText('Ollama server URL').waitFor();
		await t.page.keyboard.press('Escape');
		model.reply = says('Fine, thanks');
		await button('Get a reply').click();
		await seen('Fine, thanks');
		assert.deepEqual(model.requests[0].messages.slice(1).map((message) => message.content), ['Hi', 'How are you?']);
		assert.equal(await t.page.getByText('How are you?').count(), 1);
		assert.equal(await button('Get a reply').count(), 0);
		assert.deepEqual(t.errors, []);
	});

	it('says how to stop a reply, and keeps a message that got none', async () => {
		let respond;
		await t.context.route('http://localhost:11434/**', () => new Promise((resolve) => (respond = resolve)));
		await box().fill('Wait');
		await box().press('Enter');
		const stop = button('Stop');
		await stop.waitFor();
		assert.equal((await stop.innerText()).trim(), 'Stop');
		await box().press('Enter');
		await t.page.waitForTimeout(300);
		// Stopped any earlier, the message would go back to the box.
		for (let i = 0; i < 200 && !respond; i++) await t.page.waitForTimeout(50);
		await stop.click();
		await button('Get a reply').waitFor();
		assert.equal(await box().inputValue(), '');
		await seen('Wait');
		respond?.();
	});

	it('names a missing model', async () => {
		model.reply = { status: 404, body: '{"error":"model not found"}' };
		await box().fill('Hello?');
		await box().press('Enter');
		await seen(/Ollama doesn't have the model/);
	});

	it('changes the persona of an existing chat', async () => {
		const persona = (id, name) => ({ id, name, description: '', auto_name: false, created_at: 1, updated_at: 1 });
		await seedPage(t.page, { 'charshare:personas': { k: persona('k', 'Knight'), w: persona('w', 'Wizard') } });
		await t.page.goto(`${origin}/chats/a`);
		await t.page.getByRole('button', { name: 'Chat settings' }).click({ timeout: 20_000 });
		await t.page.getByRole('button', { name: 'Playing as' }).click();
		await button('Wizard').click();
		await seen('Playing as Wizard');
		await box().fill('Hello');
		await box().press('Enter');
		await t.page.locator('.chat-end').getByText('Wizard').waitFor();
	});

	it('tests the connection to the AI', async () => {
		await button('Settings').click();
		await t.page.locator('dialog[open]').getByText('AI', { exact: true }).click();
		const model = createServer((request, response) => {
			response.writeHead(200, { 'access-control-allow-origin': '*', 'access-control-allow-headers': '*' });
			response.end(request.method === 'OPTIONS' ? '' : '{}');
		});
		await new Promise((resolve) => model.listen(0, '127.0.0.1', resolve));
		const address = `http://127.0.0.1:${model.address().port}`;
		await t.page.getByLabel('Ollama server URL').fill(address);
		await t.page.getByLabel('Model', { exact: true }).fill('llama3.2');
		await t.page.getByText('ollama pull llama3.2', { exact: true }).waitFor();
		assert.equal(await t.page.getByText(/OLLAMA_ORIGINS/).count(), 0); // not needed for local pages
		await button('Test connection').click();
		await seen('It works');
		assert.equal(await t.page.getByText("If you don't have Ollama yet").count(), 0);
		model.closeAllConnections();
		await new Promise((resolve) => model.close(resolve));
		await t.page.getByLabel('Ollama server URL').fill(`${address}/`);
		await t.page.getByText('It works').waitFor({ state: 'detached' });
		await button('Test connection').click();
		await seen(`OLLAMA_ORIGINS=${new URL(origin).origin}`);
	});

	it('only takes web addresses as backgrounds', async () => {
		await t.page.getByRole('button', { name: 'Chat settings' }).click();
		const address = t.page.getByPlaceholder('https://…');
		await address.fill('blue');
		await button('Add').click();
		await seen("That isn't the web address of an image.");
		await address.fill('http://127.0.0.1:1/it\'s.png');
		await button('Add').click();
		await t.page.locator('[style*="it\'s.png"]').first().waitFor();
		assert.equal(await t.page.getByText("That isn't the web address").count(), 0);
	});

	it('asks before deleting a message', async () => {
		await t.page.locator('.chat').first().hover();
		await button('Delete message').click();
		await t.page.locator('dialog[open]').getByRole('button', { name: 'Cancel' }).first().click();
		await seen('1 message');
		await t.page.locator('.chat').first().hover();
		await button('Delete message').click();
		await t.page.locator('dialog[open]').getByRole('button', { name: 'Delete message' }).click();
		await seen('0 messages');
	});

	it('only writes another message when asked to', async () => {
		model.reply = says('One more thing');
		await box().press('Enter');
		assert.equal(await button('Send').isDisabled(), true);
		await t.page.waitForTimeout(500);
		assert.equal(model.requests.length, 0);
		await button('Let Aria write another message').click();
		await seen('One more thing');
		assert.equal(model.requests.length, 1);
	});

	describe('a long chat', () => {
		const COUNT = 1200;
		const long = { ...CHAT, id: 'long', root_id: 'l0', messages: [], active_child: {} };
		for (let i = 0; i < COUNT; i++) {
			long.messages.push({ id: `l${i}`, role: i % 2 ? 'user' : 'character', content: `Message ${i} `.repeat(1 + ((i * 7) % 30)), parent_id: i ? `l${i - 1}` : null, created_at: i, updated_at: i });
			if (i) long.active_child[`l${i - 1}`] = `l${i}`;
		}
		const all = () => t.page.waitForFunction((count) => document.querySelectorAll('.chat').length === count, COUNT, { timeout: 60_000 });
		/** Distance from the text box, which gets taller once tokens are counted. */
		const above = (id) => t.page.evaluate((text) => {
			const message = [...document.querySelectorAll('.chat')].find((chat) => chat.querySelector('.chat-bubble').textContent.trim().startsWith(text));
			return document.querySelector('form:has(textarea)').getBoundingClientRect().top - message.getBoundingClientRect().top;
		}, `Message ${id} `);

		beforeEach(async () => {
			await seedPage(t.page, { 'charshare:chats': { long, a: CHAT } });
			await t.page.goto(`${origin}/chats/long`);
			await box().waitFor({ timeout: 20_000 });
		});

		it('opens at the end, and stays there while older messages are added', async () => {
			await t.page.locator('.chat').last().waitFor();
			const shown = await t.page.locator('.chat').count();
			assert.ok(shown < COUNT, `${shown} rendered at once`);
			const before = await above(COUNT - 1);
			assert.ok(before > 0 && before < 500, `${before} above`);
			await all();
			assert.equal(await above(COUNT - 1), before);
		});

		it('keeps the place when scrolled up, and has all messages in order', async () => {
			await t.page.locator('.chat').last().hover();
			await t.page.mouse.wheel(0, -900);
			await t.page.waitForTimeout(500);
			const before = await above(COUNT - 6);
			await all();
			assert.ok(Math.abs((await above(COUNT - 6)) - before) <= 1);
			const numbers = await t.page.locator('.chat-bubble').evaluateAll((bubbles) => bubbles.map((bubble) => Number(bubble.textContent.match(/\d+/)[0])));
			assert.deepEqual(numbers, long.messages.map((_, i) => i));
			if (t.engine === 'chromium') assert.equal(await t.page.evaluate(() => window.find('Message 3 Message 3')), true);
			assert.deepEqual(t.errors, []);
		});

		it('adds a reply at the end, and keeps the order after deleting', async () => {
			await all();
			model.reply = says('A short answer');
			await box().fill('And now?');
			await box().press('Enter');
			await seen('A short answer');
			await button('Send').waitFor();
			const last = t.page.locator('.chat').last();
			await last.hover();
			await last.getByRole('button', { name: 'Delete message' }).click();
			await t.page.locator('dialog[open]').getByRole('button', { name: 'Delete message' }).click();
			await t.page.getByText('A short answer').waitFor({ state: 'detached' });
			assert.match(await t.page.locator('.chat').last().innerText(), /And now\?/);
			assert.equal(await t.page.locator('.chat').count(), COUNT + 1);
			assert.deepEqual(t.errors, []);
		});
	});

	it('keeps short chats at the top', async () => {
		const { y } = await t.page.locator('.chat').first().boundingBox();
		assert.ok(y < 200, `at ${y}`);
	});

	it('keeps the page from scrolling while a dialog is open', async () => {
		const overflow = () => t.page.evaluate(() => getComputedStyle(document.documentElement).overflowY);
		assert.equal(await overflow(), 'visible');
		await button('Settings').click();
		await t.page.locator('dialog[open]').waitFor();
		assert.equal(await overflow(), 'hidden');
		await t.page.keyboard.press('Escape');
		await t.page.locator('dialog[open]').waitFor({ state: 'detached' });
		assert.equal(await overflow(), 'visible');
		// These rules make adding elements slow, see vite.config.ts.
		assert.deepEqual(await t.page.evaluate(() => [...document.styleSheets].flatMap((sheet) => [...sheet.cssRules]).map((rule) => rule.cssText).filter((text) => /:root:has\(/.test(text))), []);
	});
});
