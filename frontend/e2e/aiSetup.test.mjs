import assert from 'node:assert/strict';
import { beforeEach, it } from 'node:test';
import { CHARACTER, inEachBrowser, origin, seedPage } from './setup.mjs';

const CHAT = {
	id: 'a', character_id: 'pk:id', name: 'My chat', root_id: 'm1', active_child: {}, draft: '',
	messages: [{ id: 'm1', role: 'character', content: 'Hi', parent_id: null, created_at: 1, updated_at: 1 }],
	created_at: 1, updated_at: 1
};
const headers = { 'access-control-allow-origin': '*', 'access-control-allow-headers': 'authorization, content-type, http-referer, x-title', 'access-control-allow-methods': '*' };

inEachBrowser((t) => {
	const button = (name) => t.page.getByRole('button', { name });
	const dialog = () => t.page.getByRole('dialog', { name: /Set up an AI|Your AI is ready/ });
	const card = () => t.page.getByText(/^Characters need an AI/);

	beforeEach(async () => {
		await seedPage(t.page, {
			'charshare:chats': { a: CHAT },
			'charshare:my-characters': { 'pk:id': { id: 'pk:id', published: false, character: CHARACTER } }
		});
	});

	async function open() {
		await t.page.goto(`${origin}/chats/a`);
		await card().waitFor({ timeout: 20_000 });
		await button('Set up AI').click();
		await dialog().waitFor();
	}

	it('does not look for an AI on this device before being told to', async () => {
		let asked = 0;
		await t.context.route('http://localhost:11434/**', (route) => (asked++, route.abort()));
		await open();
		await button('Not now').click();
		await dialog().waitFor({ state: 'detached' });
		await card().waitFor();
		assert.equal(asked, 0);
		assert.deepEqual(t.errors, []);
	});

	it('connects to Ollama and downloads a model there', async () => {
		const asked = [];
		const answers = {
			'/api/tags': '{"models":[]}',
			'/api/pull': '{"status":"pulling a","digest":"a","total":100,"completed":40}\n{"status":"success"}\n',
			'/api/chat': '{"message":{"content":"Ahoy"},"done":false}\n{"done":true,"done_reason":"stop"}\n'
		};
		await t.context.route('http://192.168.0.9:11434/**', (route) => {
			if (route.request().method() === 'OPTIONS') return route.fulfill({ status: 204, headers });
			const path = new URL(route.request().url()).pathname;
			asked.push([path, route.request().postDataJSON()?.model]);
			return route.fulfill({ headers, body: answers[path] });
		});
		await open();
		await button(/^On my own device/).click();
		await button(/^Yes, connect to it/).click();
		await t.page.getByLabel('Address of Ollama').fill('http://127.0.0.1:9');
		await button('Connect').click();
		await t.page.getByRole('alert').getByText(/couldn't reach Ollama/).waitFor();
		await t.page.getByLabel('Address of Ollama').fill('http://192.168.0.9:11434');
		await button('Connect').click();
		await t.page.getByText('Download an AI model?').waitFor();
		await button(/^Download \(/).click();
		await t.page.getByRole('heading', { name: 'Your AI is ready' }).waitFor();
		await button('Done').click();
		await dialog().waitFor({ state: 'detached' });
		assert.equal(await card().count(), 0);
		await t.page.getByPlaceholder(/^Message…/).fill('Hello');
		await t.page.keyboard.press('Enter');
		await t.page.getByText('Ahoy').waitFor();
		const model = asked.find(([path]) => path === '/api/pull')[1];
		assert.equal(asked.find(([path]) => path === '/api/chat')[1], model);
		assert.deepEqual(t.errors, []);
	});

	it('does not offer to set up an AI that was found to work', async () => {
		await t.context.route('http://localhost:11434/**', (route) =>
			route.request().method() === 'OPTIONS' ? route.fulfill({ status: 204, headers }) : route.fulfill({ headers, body: '{}' })
		);
		await open();
		await button(/^With an online service/).click();
		await button('Use another service').click();
		const settings = t.page.locator('dialog[open]');
		await settings.getByRole('button', { name: 'Set up AI' }).waitFor();
		await settings.getByRole('button', { name: /^Test/ }).click();
		await settings.getByRole('button', { name: 'Change AI' }).waitFor();
		assert.equal(await settings.getByRole('button', { name: 'Set up AI' }).count(), 0);
		await t.page.keyboard.press('Escape');
		await card().waitFor({ state: 'detached' });
		assert.deepEqual(t.errors, []);
	});

	it('runs the AI in the browser, and says when that fails', async () => {
		await open();
		await button(/^On my own device/).click();
		await button(/^No, or I'm not sure/).click();
		await t.page.getByText('Download an AI model?').waitFor();
		await button(/^Download \(/).click();
		await t.page.getByRole('alert').getByText(/^That didn't work/).waitFor({ timeout: 20_000 });
		assert.equal(await button(/^Download \(/).isEnabled(), true);
	});

	it('connects to OpenRouter once its terms are agreed to', async () => {
		let works = false;
		await t.context.route('https://openrouter.ai/**', (route) => {
			if (route.request().method() === 'OPTIONS') return route.fulfill({ status: 204, headers });
			if (!works) return route.fulfill({ status: 401, headers, body: '{"error":{"message":"No auth"}}' });
			return route.fulfill({ headers, body: 'data: {"choices":[{"delta":{"content":"Hi"}}]}\n\ndata: [DONE]\n\n' });
		});
		await open();
		await button(/^With an online service/).click();
		await t.page.getByLabel(/^Key/).fill('secret');
		assert.equal(await button('Connect').isDisabled(), true);
		await t.page.getByLabel(/I agree to its terms/).check();
		await button('Connect').click();
		await t.page.getByRole('alert').getByText(/didn't accept the API key/).waitFor();
		works = true;
		await button('Connect').click();
		await t.page.getByRole('heading', { name: 'Your AI is ready' }).waitFor();
		await t.page.keyboard.press('Escape');
		await dialog().waitFor({ state: 'detached' });
		assert.equal(await card().count(), 0);
	});

	it('leads to the settings for other services, and back from there', async () => {
		await open();
		await button(/^With an online service/).click();
		await button('Use another service').click();
		await t.page.getByText(/^Not sure what to enter here/).waitFor();
		await t.page.locator('dialog[open]').getByRole('button', { name: 'Set up AI' }).click();
		await dialog().waitFor();
		await button('Not now').click();
		await dialog().waitFor({ state: 'detached' });
		await t.page.getByLabel('Ollama server URL').waitFor();
	});
});
