import { gunzipSync } from 'fflate';
import { createStore, get, keys, promisifyRequest } from 'idb-keyval';
import './gen/wasm_exec.js';
import wasmUrl from './gen/core.wasm.gz?url';

declare const Go: new () => { importObject: WebAssembly.Imports; run(instance: WebAssembly.Instance): Promise<void> };

const scope = globalThis as unknown as {
	coreCall(id: string, operation: string, input: string): void;
	coreCancel(id: string): void;
	coreEvent(id: string, event: string): void;
	coreReply(id: string, output?: string, error?: string): void;
	coreReady(): void;
	coreStorage: typeof storage;
	corePBKDF2: typeof pbkdf2;
};

// idb-keyval's default database. Values are plain objects, not JSON text.
const database = createStore('keyval-store', 'keyval');

const storage = {
	async get(key: string): Promise<string | undefined> {
		return JSON.stringify(await get(key, database));
	},
	/** Only of Charshare, as other sites on the same origin may use the same
	 *  database. */
	async keys(): Promise<string[]> {
		return (await keys(database)).filter((key) => typeof key === 'string' && key.startsWith('charshare:')) as string[];
	},
	/** A transaction, so it's saved completely or not at all. */
	write(documents: string, remove: string[]): Promise<void> {
		const put = Object.entries(JSON.parse(documents));
		return database('readwrite', (store) => {
			for (const [key, value] of put) store.put(value, key);
			for (const key of remove) store.delete(key);
			return promisifyRequest(store.transaction);
		});
	}
};

async function pbkdf2(passphrase: string, salt: Uint8Array<ArrayBuffer>, iterations: number, size: number) {
	const key = await crypto.subtle.importKey('raw', new TextEncoder().encode(passphrase), 'PBKDF2', false, ['deriveBits']);
	return new Uint8Array(await crypto.subtle.deriveBits({ name: 'PBKDF2', hash: 'SHA-256', salt, iterations }, key, size * 8));
}

const DOWNLOAD_ATTEMPTS = 3;

async function download(): Promise<Uint8Array<ArrayBuffer>> {
	for (let attempt = 1; ; attempt++) {
		try {
			const response = await fetch(wasmUrl);
			if (!response.ok) throw new Error(`HTTP ${response.status}`);
			return new Uint8Array(await response.arrayBuffer());
		} catch (error) {
			if (attempt === DOWNLOAD_ATTEMPTS) throw error;
			await new Promise((resolve) => setTimeout(resolve, 500 * 2 ** attempt));
		}
	}
}

// Some hosts label the file as gzip-encoded, so the browser has already
// unpacked it. fflate also covers Safari before 16.4, which has no
// DecompressionStream.
function unpack(bytes: Uint8Array<ArrayBuffer>): Uint8Array<ArrayBuffer> {
	return bytes[0] === 0x1f && bytes[1] === 0x8b ? gunzipSync(bytes) : bytes;
}

function fail(error: unknown): void {
	postMessage({ type: 'fatal', message: error instanceof Error ? error.message : String(error) });
}

async function start(): Promise<void> {
	const bytes = unpack(await download());
	const go = new Go();
	const { instance } = await WebAssembly.instantiate(bytes, go.importObject);
	scope.coreStorage = storage;
	scope.corePBKDF2 = pbkdf2;
	scope.coreEvent = (id, event) => postMessage({ type: 'event', id: Number(id), event });
	scope.coreReply = (id, output, error) => postMessage({ type: 'result', id: Number(id), output, error });
	scope.coreReady = () => {
		type Request = { id: number; operation: string; input: string } | { cancel: number };
		onmessage = ({ data }: MessageEvent<Request>) => {
			try {
				// If Go crashes there is no reply, but go.run settles.
				if ('cancel' in data) scope.coreCancel(String(data.cancel));
				else scope.coreCall(String(data.id), data.operation, data.input);
			} catch (error) {
				fail(error);
			}
		};
		postMessage({ type: 'ready' });
	};
	await go.run(instance);
	throw new Error('core stopped');
}

start().catch(fail);
