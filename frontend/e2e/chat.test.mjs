import assert from 'node:assert/strict';
import { createServer } from 'node:http';
import { beforeEach, it } from 'node:test';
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
});
