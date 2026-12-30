/** Runs the real Go core in tests, with storage in memory. */
import { readFileSync } from 'node:fs';
import { gunzipSync } from 'node:zlib';
import { newAbortError, type CallOptions } from './client';
import { coreCrypto, type CoreStorage } from './platform';
import './gen/wasm_exec.js';

export { CoreError, CoreUnavailableError } from './client';

interface PendingCall {
	resolve(output: string): void;
	reject(error: Error): void;
	onEvent?: (event: never) => void;
}

const pending = new Map<string, PendingCall>();
let nextId = 0;
let started: Promise<Core> | null = null;

// eslint-disable-next-line @typescript-eslint/no-explicit-any
const scope = globalThis as any;

function memoryStorage(documents: Map<string, string>): CoreStorage {
	return {
		get: async (key) => documents.get(key),
		keys: async () => [...documents.keys()],
		write: async (put, remove, expect) => {
			if (expect.some(([key, json]) => documents.get(key) !== json)) return false;
			// As the browser's store does, which keeps objects.
			for (const [key, json] of put) documents.set(key, JSON.stringify(JSON.parse(json)));
			for (const key of remove) documents.delete(key);
			return true;
		}
	};
}

interface Core {
	call(id: string, operation: string, input: string): void;
	cancel(id: string): void;
}

/** Runs another core, whose first call has to finish before the next one is
 *  started. */
export async function startCore(documents = new Map<string, string>()): Promise<Core> {
	scope.coreStorage = memoryStorage(documents);
	scope.coreCrypto = coreCrypto;
	scope.coreEvent = (id: string, event: string) => pending.get(id)?.onEvent?.(JSON.parse(event) as never);
	scope.coreReply = (id: string, output?: string, error?: string) => {
		const call = pending.get(id);
		pending.delete(id);
		if (error === undefined) call?.resolve(output ?? 'null');
		else call?.reject(new Error(error));
	};
	const go = new scope.Go();
	const wasm = gunzipSync(readFileSync(new URL('./gen/core.wasm.gz', import.meta.url)));
	const { instance } = await WebAssembly.instantiate(new Uint8Array(wasm), go.importObject);
	await new Promise<void>((resolve) => {
		scope.coreReady = resolve;
		void go.run(instance);
	});
	return { call: scope.coreCall, cancel: scope.coreCancel };
}

export async function callCore<T, E = never>(operation: string, input: unknown, options?: CallOptions<E>): Promise<T> {
	return callIn(await (started ??= startCore()), operation, input, options);
}

export async function callIn<T, E = never>(
	core: Core,
	operation: string,
	input: unknown,
	{ signal, onEvent }: CallOptions<E> = {}
): Promise<T> {
	const request = JSON.stringify(input);
	const id = String(nextId++);
	try {
		const output = await new Promise<string>((resolve, reject) => {
			pending.set(id, { resolve, reject, onEvent });
			signal?.addEventListener('abort', () => core.cancel(id));
			core.call(id, operation, request);
		});
		return JSON.parse(output) as T;
	} catch (error) {
		throw signal?.aborted ? newAbortError() : error;
	}
}
