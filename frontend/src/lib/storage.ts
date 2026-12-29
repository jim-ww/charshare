/** Saved data, kept by the Go core: in IndexedDB on the web, in files in the
 *  desktop app, optionally encrypted. */
import { delMany, entries } from 'idb-keyval';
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

// Nothing may be saved again while and after everything is erased, so calls
// don't finish from then on. The page is reloaded.
let erasing = false;
const never = () => new Promise<never>(() => {});

const call: typeof callCore = (...parameters) => (erasing ? never() : callCore(...parameters));

/** Runs a core operation that uses saved data. */
export function run<T>(operation: string, input: unknown = null): Promise<T> {
	if (erasing) return never();
	const result = last.then(() => call<T>(operation, input));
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
	if (erasing) return never();
	let ready = () => {};
	const begun = new Promise<void>((resolve) => (ready = resolve));
	const { onEvent } = options;
	const result = last.then(() => {
		if (!onEvent) ready();
		return call<T, E>(operation, input, {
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
	return call<T, E>(operation, input, options);
}

function warnBeforeLeaving(event: BeforeUnloadEvent): void {
	event.preventDefault();
}

/** Asks before leaving the page until the operation is done. */
async function trackUnsaved<T>(operation: Promise<T>): Promise<T> {
	if (erasing) return operation;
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
	reloadWhenErasedElsewhere();
	const status = await run<StorageStatus>('storage.status', null);
	if (!isWailsDesktop()) return status;
	if (!status.empty) {
		localStorage.setItem(MOVED_KEY, 'true');
		return status;
	}
	// Earlier desktop versions kept their data in the webview. It's copied as
	// is, even if encrypted, and the original stays where it was. If there was
	// data here before, the user has erased it, maybe in the terminal app.
	if (localStorage.getItem(MOVED_KEY)) return status;
	const old = await webviewData();
	if (old.length === 0) return status;
	await run('storage.import', Object.fromEntries(old));
	return run('storage.status', null);
}

const MOVED_KEY = 'charshare:movedFromWebview';

const webviewData = async () =>
	(await entries<string, unknown>()).filter(([key]) => String(key).startsWith(KEY_PREFIX));

// Tells other tabs, which would save what they still have. The one that sends
// something doesn't receive it.
let otherTabs: BroadcastChannel | null = null;

function reloadWhenErasedElsewhere(): void {
	if (otherTabs || isWailsDesktop() || typeof window === 'undefined') return;
	otherTabs = new BroadcastChannel('charshare:erase');
	otherTabs.onmessage = ({ data }) => {
		stopSaving();
		if (data === 'done') location.reload();
	};
}

function stopSaving(): void {
	erasing = true;
	globalThis.removeEventListener?.('beforeunload', warnBeforeLeaving);
}

/** Deletes everything the core has saved. The page must be reloaded after it,
 *  as nothing can be saved anymore. */
export async function erase(): Promise<void> {
	stopSaving();
	otherTabs?.postMessage('start');
	try {
		// Doesn't wait for others, as it stops them.
		await callCore('storage.erase', null);
		if (isWailsDesktop()) await delMany((await webviewData()).map(([key]) => key));
	} catch (error) {
		erasing = false;
		last = Promise.resolve();
		throw error;
	} finally {
		otherTabs?.postMessage('done');
	}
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
