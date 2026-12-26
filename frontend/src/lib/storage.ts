/** Saved data, kept by the Go core: in IndexedDB on the web, in files in the
 *  desktop app, optionally encrypted. */
import { entries } from 'idb-keyval';
import { callCore } from '$lib/core';
import { notify } from '$lib/state/notifications.svelte';
import { isWailsDesktop } from '$lib/wails';
import { m } from '$lib/paraglide/messages.js';

const KEY_PREFIX = 'charshare:';

export interface StorageStatus {
	encrypted: boolean;
	locked: boolean;
	/** Nothing has ever been saved. */
	empty: boolean;
}

// One at a time, so that saves of the same key can't overtake each other.
let last: Promise<unknown> = Promise.resolve();
let unsaved = 0;
let warned = false;

function run<T>(operation: string, input: unknown): Promise<T> {
	const result = last.then(() => callCore<T>(`storage.${operation}`, input));
	last = result.catch(() => {});
	return result;
}

function warnBeforeLeaving(event: BeforeUnloadEvent): void {
	event.preventDefault();
}

async function save(operation: string, input: unknown): Promise<void> {
	if (unsaved++ === 0) globalThis.addEventListener?.('beforeunload', warnBeforeLeaving);
	try {
		await run(operation, input);
		warned = false;
	} catch (error) {
		if (!warned) {
			warned = true;
			const message = error instanceof Error ? error.message : String(error);
			notify(m.storage_save_failed({ message }), { kind: 'error', duration: 0 });
		}
		throw error;
	} finally {
		if (--unsaved === 0) globalThis.removeEventListener?.('beforeunload', warnBeforeLeaving);
	}
}

/** Must finish before anything else here is used. */
export async function openStorage(): Promise<StorageStatus> {
	const status = await run<StorageStatus>('status', null);
	if (!status.empty || !isWailsDesktop()) return status;
	// Earlier desktop versions kept their data in the webview. It's copied as
	// is, even if encrypted, and the original stays where it was.
	const old = (await entries<string, unknown>()).filter(([key]) => String(key).startsWith(KEY_PREFIX));
	if (old.length === 0) return status;
	await run('import', Object.fromEntries(old));
	return run('status', null);
}

export async function get<T>(key: string): Promise<T | undefined> {
	return (await run<T | null>('get', key)) ?? undefined;
}

export const set = (key: string, value: unknown): Promise<void> => save('set', { key, value });
export const del = (key: string): Promise<void> => save('delete', key);

export const storageStatus = (): Promise<StorageStatus> => run('status', null);
export const unlock = (passphrase: string): Promise<void> => run('unlock', passphrase);
export const enableEncryption = (passphrase: string): Promise<void> => run('encrypt', passphrase);
export const disableEncryption = (passphrase: string): Promise<void> => run('decrypt', passphrase);
export const changePassphrase = (current: string, next: string): Promise<void> =>
	run('changePassphrase', { current, next });
