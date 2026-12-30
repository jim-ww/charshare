import { afterEach, expect, it, vi } from 'vitest';
import { coreCrypto } from './platform';
import { callIn, startCore } from './testCore';

const VALUE = { text: 'päss 👋 '.repeat(1000) };
type Documents = Map<string, string>;

/** With the browser's encryption, or Go's as on plain HTTP. */
async function start(documents: Documents, native: boolean) {
	const { crypto } = globalThis;
	if (!native) vi.stubGlobal('crypto', { getRandomValues: crypto.getRandomValues.bind(crypto) });
	const core = await startCore(documents);
	await callIn(core, 'storage.status', null);
	vi.unstubAllGlobals();
	return <T>(operation: string, input: unknown) => callIn<T>(core, operation, input);
}

async function encrypted(native: boolean): Promise<Documents> {
	const documents: Documents = new Map([['charshare:before', JSON.stringify(VALUE)]]);
	const call = await start(documents, native);
	await call('storage.encrypt', 'secret');
	await call('storage.set', { key: 'charshare:after', value: VALUE });
	expect([...documents.values()].join()).not.toContain('👋');
	return documents;
}

afterEach(() => vi.restoreAllMocks());

for (const native of [true, false]) {
	const [one, other] = native ? ['the browser', 'Go'] : ['Go', 'the browser'];

	it(`opens with ${other} what ${one} has encrypted`, async () => {
		const used = [vi.spyOn(coreCrypto, 'seal'), vi.spyOn(coreCrypto, 'open'), vi.spyOn(coreCrypto, 'pbkdf2')];
		const documents = await encrypted(native);
		expect(used.map((spy) => spy.mock.calls.length > 0)).toEqual([native, false, native]);
		used.forEach((spy) => spy.mockClear());

		const call = await start(documents, !native);
		await call('storage.unlock', 'secret');
		expect(await call('storage.get', 'charshare:before')).toEqual(VALUE);
		expect(await call('storage.get', 'charshare:after')).toEqual(VALUE);
		expect(used.map((spy) => spy.mock.calls.length > 0)).toEqual([false, !native, !native]);

		await call('storage.decrypt', 'secret');
		expect(JSON.parse(documents.get('charshare:after')!)).toEqual(VALUE);
	}, 60_000);

	it(`reports data that was changed after ${one} encrypted it`, async () => {
		const documents = await encrypted(native);
		const document = JSON.parse(documents.get('charshare:after')!);
		const sealed = Buffer.from(document.data, 'base64');
		sealed[sealed.length - 1] ^= 1;
		documents.set('charshare:after', JSON.stringify({ ...document, data: sealed.toString('base64') }));
		for (const reader of [true, false]) {
			const call = await start(documents, reader);
			await call('storage.unlock', 'secret');
			await expect(call('storage.get', 'charshare:after')).rejects.toThrow('charshare:after');
			expect(await call('storage.get', 'charshare:before')).toEqual(VALUE);
		}
	}, 60_000);
}
