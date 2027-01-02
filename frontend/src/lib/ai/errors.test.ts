import { describe, expect, it } from 'vitest';
import type { ProviderConfig } from '$lib/types';
import { createServer, type RequestListener } from 'node:http';
import type { AddressInfo } from 'node:net';
import { run } from '$lib/storage';
import { __setPreferencesForTests, DEFAULT_PREFERENCES } from '$lib/state/preferences.svelte';
import { describeAiError, describeFailedCheck, type FailedCheck } from './errors';

const ollama = { provider: 'ollama', baseUrl: 'http://localhost:11434', model: 'llama' } as ProviderConfig;
const openrouter = { provider: 'openrouter', apiKey: '', model: 'a/b' } as ProviderConfig;
const custom = (baseUrl: string) => ({ provider: 'openai_compatible', baseUrl, apiKey: '', model: 'x' }) as ProviderConfig;
const site = new URL('https://example.com/app/');

const describeText = (text: string, provider: ProviderConfig, page: URL | null = null) => describeAiError(new Error(text), provider, page);

describe('describeAiError', () => {
	it('names the address of an AI that cannot be reached, and keeps the details', () => {
		const text = 'Ollama request failed: dial tcp 127.0.0.1:11434: connect: connection refused';
		const problem = describeText(text, ollama);
		expect(problem.message).toContain('http://localhost:11434');
		expect(problem.message).not.toContain('dial tcp');
		expect(problem).toMatchObject({ details: text, settings: true });
	});

	it('says how to let a website use Ollama', () => {
		const { message } = describeText('Ollama request failed: TypeError: Failed to fetch', ollama, site);
		expect(message).toContain('OLLAMA_ORIGINS=https://example.com');
	});

	it('explains insecure addresses on secure pages, except on this device', () => {
		const failed = 'OpenAI-compatible request failed: TypeError: NetworkError when attempting to fetch resource.';
		expect(describeText(failed, custom('http://192.168.0.2:8080'), site).message).toContain('https://');
		expect(describeText(failed, custom('http://127.0.0.1:8080'), site).message).toContain('accepts requests from https://example.com');
	});

	it('recognizes missing models', () => {
		const { message } = describeText('Ollama request failed: 404 {"error":"model \'llama\' not found"}', ollama);
		expect(message).toContain('"llama"');
		expect(describeText('OpenRouter request failed: 400 a/b is not a valid model ID', openrouter).message).toContain('"a/b"');
	});

	it('tells missing keys from wrong ones', () => {
		const text = 'OpenRouter request failed: 401 {"error":{"message":"No auth credentials found"}}';
		expect(describeText(text, openrouter).message).toContain('needs an API key');
		expect(describeText(text, { ...openrouter, apiKey: 'k' } as ProviderConfig).message).toContain("didn't accept");
	});

	it('asks for an address if there is none', () => {
		expect(describeText('OpenAI-compatible request failed: unsupported protocol scheme ""', custom('')).message).toContain('Enter its address');
	});

	it('leaves other errors alone', () => {
		expect(describeText('Chat not found', ollama)).toEqual({ message: 'Something went wrong: Chat not found', settings: false });
	});
});

/** Lets the core talk to a server, and returns the errors of asking for text
 *  and of testing the connection. */
async function failuresWith(listener: RequestListener | null, change: Partial<ProviderConfig> = {}) {
	const server = createServer(listener ?? (() => {}));
	await new Promise<void>((resolve) => server.listen(0, '127.0.0.1', resolve));
	const baseUrl = `http://127.0.0.1:${(server.address() as AddressInfo).port}`;
	if (!listener) await new Promise((resolve) => server.close(resolve));
	const provider = { ...DEFAULT_PREFERENCES.providerConfigs.ollama, baseUrl, model: 'llama', ...change } as ProviderConfig;
	__setPreferencesForTests({ provider });
	try {
		const error = await run('ai.field', { field: 'personality', card: {}, instructions: '' }).then(() => null, (error) => error);
		const check = await run<FailedCheck | null>('ai.check');
		return {
			asked: error && describeAiError(error, provider, null),
			checked: check && describeFailedCheck(check, provider, null)
		};
	} finally {
		server.closeAllConnections();
		server.close();
	}
}

const answer = (status: number, body: string): RequestListener => (_, response) => response.writeHead(status).end(body);

describe('errors of the core', () => {
	it.each([
		['nothing is there', null, 'reach one at http://127.0.0.1'],
		['the model is missing', answer(404, '{"error":"model \'llama\' not found"}'), 'have the model "llama"'],
		['another server is there', answer(200, '<html>'), 'not like an AI'],
		['the address is wrong', answer(404, 'nope'), 'not like an AI'],
		['it is too busy', answer(429, 'slow down'), 'too many requests'],
		['it fails', answer(500, 'oops'), "couldn't write a reply"]
	])('are recognized when %s', async (_, listener, expected) => {
		const { asked, checked } = await failuresWith(listener);
		expect(asked?.message).toContain(expected);
		expect(checked?.message).toContain(expected);
	});

	it('are recognized when a key is needed', async () => {
		const other = { provider: 'openai_compatible' } as Partial<ProviderConfig>;
		const missing = await failuresWith(answer(401, 'no'), { ...other, apiKey: '' });
		expect(missing.asked?.message).toContain('needs an API key');
		expect(missing.checked?.message).toContain('needs an API key');
		const wrong = await failuresWith(answer(403, 'no'), { ...other, apiKey: 'k' });
		expect(wrong.asked?.message).toContain('accept the API key');
		expect(wrong.checked?.message).toContain('accept the API key');
	});

	it('are recognized when a reply fails or takes too long', async () => {
		const part = '{"message":{"content":"Hel"}}\n';
		const broken = await failuresWith((_, response) => {
			response.write(part);
			setTimeout(() => response.destroy(), 100);
		});
		expect(broken.asked?.message).toContain('stopped in the middle');
		const slow = await failuresWith((request, response) => {
			if (request.url === '/api/show') response.end('{}');
		}, { request_timeout_seconds: 0.2 });
		expect(slow.asked?.message).toContain('took too long');
		expect(slow.checked).toBeNull();
	});

	it('explain what browsers do not tell', () => {
		const check: FailedCheck = { problem: 'unreachable', message: 'TypeError: Failed to fetch' };
		expect(describeFailedCheck(check, ollama, site).message).toContain('OLLAMA_ORIGINS=https://example.com');
		expect(describeFailedCheck(check, custom('http://192.168.0.2:8080'), site).message).toContain('https://');
		expect(describeFailedCheck(check, custom(''), site).message).toContain('Enter its address');
		const saved = { ...DEFAULT_PREFERENCES.providerConfigs.openrouter, apiKey: 'k' };
		const refused: FailedCheck = { problem: 'unauthorized', message: 'OpenRouter request failed: 401 no' };
		expect(describeFailedCheck(refused, saved, site).message).toContain('accept the API key');
	});
});
