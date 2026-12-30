/** What the Go core uses of the browser, see cmd/core-wasm/browser.go. */
import { createStore, get, keys, promisifyRequest } from 'idb-keyval';

type Bytes = Uint8Array<ArrayBuffer>;

/** Only exists on HTTPS and localhost. */
export const coreCrypto = {
	async pbkdf2(passphrase: string, salt: Bytes, iterations: number, size: number): Promise<Bytes> {
		const key = await crypto.subtle.importKey('raw', new TextEncoder().encode(passphrase), 'PBKDF2', false, ['deriveBits']);
		return new Uint8Array(await crypto.subtle.deriveBits({ name: 'PBKDF2', hash: 'SHA-256', salt, iterations }, key, size * 8));
	},
	async seal(key: Bytes, iv: Bytes, plain: Bytes): Promise<Bytes> {
		const imported = await crypto.subtle.importKey('raw', key, 'AES-GCM', false, ['encrypt']);
		return new Uint8Array(await crypto.subtle.encrypt({ name: 'AES-GCM', iv }, imported, plain));
	},
	async open(key: Bytes, iv: Bytes, sealed: Bytes): Promise<Bytes> {
		const imported = await crypto.subtle.importKey('raw', key, 'AES-GCM', false, ['decrypt']);
		return new Uint8Array(await crypto.subtle.decrypt({ name: 'AES-GCM', iv }, imported, sealed));
	}
};

/** Keeps documents as JSON text, which the browser's store does as plain
 *  objects. */
export interface CoreStorage {
	get(key: string): Promise<string | undefined>;
	keys(): Promise<string[]>;
	/** Changes everything or nothing. Returns false if a document isn't as
	 *  expected, where undefined means that there is none. */
	write(put: [string, string][], remove: string[], expect: [string, string | undefined][]): Promise<boolean>;
}

export function browserStorage(): CoreStorage {
	const database = createStore('keyval-store', 'keyval'); // idb-keyval's default
	return {
		async get(key) {
			return JSON.stringify(await get(key, database));
		},
		/** Only of Charshare, as other sites on the same origin may use the same
		 *  database. */
		async keys() {
			return (await keys(database)).filter((key) => typeof key === 'string' && key.startsWith('charshare:')) as string[];
		},
		write(put, remove, expect) {
			const values = put.map(([key, json]) => [key, JSON.parse(json)] as const);
			return database('readwrite', async (store) => {
				const done = promisifyRequest(store.transaction);
				// Other tabs can't write until the transaction is over.
				const stored = await Promise.all(expect.map(([key]) => promisifyRequest(store.get(key))));
				const unchanged = expect.every(([, json], i) => JSON.stringify(stored[i]) === json);
				if (unchanged) {
					for (const [key, value] of values) store.put(value, key);
					for (const key of remove) store.delete(key);
				}
				await done;
				return unchanged;
			});
		}
	};
}
