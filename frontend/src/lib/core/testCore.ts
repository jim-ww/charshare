/** Runs the real Go core in tests, with storage in memory. */
import { readFileSync } from 'node:fs';
import { gunzipSync } from 'node:zlib';
import { newAbortError, type CallOptions } from './client';
import './gen/wasm_exec.js';

export { CoreError, CoreUnavailableError } from './client';

interface PendingCall {
	resolve(output: string): void;
	reject(error: Error): void;
	onEvent?: (event: never) => void;
}

const documents = new Map<string, string>();
const pending = new Map<string, PendingCall>();
let nextId = 0;
let started: Promise<void> | null = null;

// eslint-disable-next-line @typescript-eslint/no-explicit-any
const scope = globalThis as any;

async function start(): Promise<void> {
	scope.coreStorage = {
		get: async (key: string) => documents.get(key),
		keys: async () => [...documents.keys()],
		write: async (put: string, remove: string[]) => {
			for (const [key, value] of Object.entries(JSON.parse(put))) documents.set(key, JSON.stringify(value));
			for (const key of remove) documents.delete(key);
		}
	};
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
}

export async function callCore<T, E = never>(
	operation: string,
	input: unknown,
	{ signal, onEvent }: CallOptions<E> = {}
): Promise<T> {
	const request = JSON.stringify(input);
	await (started ??= start());
	const id = String(nextId++);
	try {
		const output = await new Promise<string>((resolve, reject) => {
			pending.set(id, { resolve, reject, onEvent });
			signal?.addEventListener('abort', () => scope.coreCancel(id));
			scope.coreCall(id, operation, request);
		});
		return JSON.parse(output) as T;
	} catch (error) {
		throw signal?.aborted ? newAbortError() : error;
	}
}
