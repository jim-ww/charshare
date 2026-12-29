import { describe, expect, it } from 'vitest';
import type { ProviderConfig } from '$lib/types';
import { describeAiError } from './errors';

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
