import { beforeEach, describe, expect, it, vi } from 'vitest';
import { base64ToBytes, bytesToBase64 } from '$lib/base64';
import { getNotifications } from '$lib/state/notifications.svelte';
import { downloadFile, exportFile } from './download';

const saveFile = vi.hoisted(() => vi.fn(async (_name: string, _data: string): Promise<[boolean, string]> => [true, '']));
vi.mock('$lib/wails', () => ({ isWailsDesktop: () => true, saveFile }));

beforeEach(() => saveFile.mockClear());

describe('base64', () => {
	it('round-trips every byte value across chunk boundaries', () => {
		const bytes = Uint8Array.from({ length: 100_000 }, (_, i) => (i * 7) & 0xff);
		expect(base64ToBytes(bytesToBase64(bytes))).toEqual(bytes);
	});
});

describe('in Wails', () => {
	it('saves through the native dialog', async () => {
		await downloadFile('ünï', 'a.json');
		expect(saveFile).toHaveBeenCalledWith('a.json', Buffer.from('ünï').toString('base64'));
	});

	it('tells apart whether the user saved or canceled', async () => {
		expect(await downloadFile('x', 'a.json')).toBe(true);
		saveFile.mockResolvedValueOnce([false, '']);
		expect(await downloadFile('x', 'a.json')).toBe(false);
	});

	it('tells the user when saving fails', async () => {
		saveFile.mockResolvedValueOnce([false, 'disk full']);
		await exportFile(() => 'x', 'a.json');
		expect(getNotifications().at(-1)?.message).toContain('disk full');
	});
});
