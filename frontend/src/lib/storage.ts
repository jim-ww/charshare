/** Saved data, kept by the Go core: in IndexedDB on the web, in files in the
 *  desktop app, optionally encrypted. */
import { entries } from 'idb-keyval';
import { callCore } from '$lib/core';
import type { CallOptions } from '$lib/core/client';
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

/** Runs a core operation that uses saved data. */
export function run<T>(operation: string, input: unknown = null): Promise<T> {
	const result = last.then(() => callCore<T>(operation, input));
	last = result.catch(() => {});
	return result;
}

/** Runs an operation that takes long and only uses saved data as it is now, so
 *  that others needn't wait for it to finish. With `onEvent`, they wait for the
 *  first event. */
export async function runAlongside<T, E = never>(
	operation: string,
	input: unknown,
	options: CallOptions<E> = {}
): Promise<T> {
	let ready = () => {};
	const begun = new Promise<void>((resolve) => (ready = resolve));
	const { onEvent } = options;
	const result = last.then(() => {
		if (!onEvent) ready();
		return callCore<T, E>(operation, input, {
			signal: options.signal,
			onEvent:
				onEvent &&
				((event) => {
					ready();
					onEvent(event);
				})
		});
	});
	last = Promise.race([begun, result.catch(() => {})]);
	return onEvent ? trackUnsaved(result) : result;
}

/** Runs an operation that reports progress until canceled or done, without
 *  making others wait. */
export async function watch<T, E>(operation: string, input: unknown, options: CallOptions<E>): Promise<T> {
	await last;
	return callCore<T, E>(operation, input, options);
}

function warnBeforeLeaving(event: BeforeUnloadEvent): void {
	event.preventDefault();
}

/** Asks before leaving the page until the operation is done. */
async function trackUnsaved<T>(operation: Promise<T>): Promise<T> {
	if (unsaved++ === 0) globalThis.addEventListener?.('beforeunload', warnBeforeLeaving);
	try {
		return await operation;
	} finally {
		if (--unsaved === 0) globalThis.removeEventListener?.('beforeunload', warnBeforeLeaving);
	}
}

/** Like {@link run}, but tells the user if it fails. For changes that must not
 *  get lost, as opposed to ones that report their own errors. */
export async function save<T>(operation: string, input: unknown = null): Promise<T> {
	try {
		const result = await trackUnsaved(run<T>(operation, input));
		warned = false;
		return result;
	} catch (error) {
		if (!warned) {
			warned = true;
			const message = error instanceof Error ? error.message : String(error);
			notify(m.storage_save_failed({ message }), { kind: 'error', duration: 0 });
		}
		throw error;
	}
}

/** Must finish before anything else here is used. */
export async function openStorage(): Promise<StorageStatus> {
	const status = await run<StorageStatus>('storage.status', null);
	if (!status.empty || !isWailsDesktop()) return status;
	// Earlier desktop versions kept their data in the webview. It's copied as
	// is, even if encrypted, and the original stays where it was.
	const old = (await entries<string, unknown>()).filter(([key]) => String(key).startsWith(KEY_PREFIX));
	if (old.length === 0) return status;
	await run('storage.import', Object.fromEntries(old));
	return run('storage.status', null);
}

export async function get<T>(key: string): Promise<T | undefined> {
	return (await run<T | null>('storage.get', key)) ?? undefined;
}

export const set = (key: string, value: unknown): Promise<void> => save('storage.set', { key, value });
export const del = (key: string): Promise<void> => save('storage.delete', key);

export const storageStatus = (): Promise<StorageStatus> => run('storage.status', null);
export const unlock = (passphrase: string): Promise<void> => run('storage.unlock', passphrase);
export const enableEncryption = (passphrase: string): Promise<void> => run('storage.encrypt', passphrase);
export const disableEncryption = (passphrase: string): Promise<void> => run('storage.decrypt', passphrase);
export const changePassphrase = (current: string, next: string): Promise<void> =>
	run('storage.changePassphrase', { current, next });
