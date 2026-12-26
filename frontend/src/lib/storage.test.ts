import 'fake-indexeddb/auto';
import { beforeEach, describe, expect, it, vi } from 'vitest';
import { clear, entries, set as idbSet } from 'idb-keyval';

const { callCore, notify, desktop } = vi.hoisted(() => ({
	callCore: vi.fn<(operation: string, input: unknown) => Promise<unknown>>(),
	notify: vi.fn(),
	desktop: { value: false }
}));
vi.mock('$lib/core', () => ({ callCore }));
vi.mock('$lib/state/notifications.svelte', () => ({ notify }));
vi.mock('$lib/wails', () => ({ isWailsDesktop: () => desktop.value }));
vi.mock('$lib/paraglide/messages.js', () => ({ m: { storage_save_failed: ({ message }: { message: string }) => message } }));

const storage = await import('./storage');

beforeEach(async () => {
	callCore.mockReset();
	notify.mockReset();
	desktop.value = false;
	await clear();
});

describe('storage', () => {
	it('saves in order, even if an earlier save is slower', async () => {
		const done: unknown[] = [];
		callCore.mockImplementation(async (_, input) => {
			const { value } = input as { value: number };
			await new Promise((resolve) => setTimeout(resolve, 20 - value * 10));
			done.push(value);
		});
		await Promise.all([0, 1, 2].map((value) => storage.set('charshare:a', value)));
		expect(done).toEqual([0, 1, 2]);
	});

	it('warns once when saves fail, and again after one succeeded', async () => {
		callCore.mockRejectedValue(new Error('disk full'));
		await expect(storage.set('charshare:a', 1)).rejects.toThrow('disk full');
		await expect(storage.set('charshare:a', 1)).rejects.toThrow('disk full');
		expect(notify).toHaveBeenCalledTimes(1);
		callCore.mockResolvedValue({});
		await storage.set('charshare:a', 1);
		callCore.mockRejectedValue(new Error('disk full'));
		await expect(storage.del('charshare:a')).rejects.toThrow('disk full');
		expect(notify).toHaveBeenCalledTimes(2);
	});

	it('reports missing values as undefined', async () => {
		callCore.mockResolvedValue(null);
		expect(await storage.get('charshare:a')).toBeUndefined();
	});
});

describe('openStorage', () => {
	const status = (empty: boolean) => ({ encrypted: false, locked: false, empty });
	const imports = () => callCore.mock.calls.filter(([operation]) => operation === 'storage.import');

	beforeEach(async () => {
		desktop.value = true;
		await idbSet('charshare:chats', { a: 1 });
		await idbSet('charshare:encryption-meta', { version: 1 });
		await idbSet('unrelated', 1);
	});

	it('copies data from the webview into an empty desktop store, keeping the original', async () => {
		callCore.mockResolvedValue(status(true));
		await storage.openStorage();
		expect(imports()).toEqual([
			['storage.import', { 'charshare:chats': { a: 1 }, 'charshare:encryption-meta': { version: 1 } }]
		]);
		expect(await entries()).toHaveLength(3);
	});

	it('fails if the copy fails, so nothing new is saved in its place', async () => {
		callCore.mockImplementation(async (operation) => {
			if (operation === 'storage.import') throw new Error('disk full');
			return status(true);
		});
		await expect(storage.openStorage()).rejects.toThrow('disk full');
	});

	it('copies nothing on the web, or if the store has data', async () => {
		callCore.mockResolvedValue(status(false));
		await storage.openStorage();
		desktop.value = false;
		callCore.mockResolvedValue(status(true));
		await storage.openStorage();
		expect(imports()).toEqual([]);
	});
});
