/** Runs the real Go core in tests, with storage in memory. */
import { readFileSync } from 'node:fs';
import { gunzipSync } from 'node:zlib';
import './gen/wasm_exec.js';

export { CoreError, CoreUnavailableError } from './client';

const documents = new Map<string, string>();
const pending = new Map<number, { resolve(output: string): void; reject(error: Error): void }>();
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
	scope.coreReply = (id: number, output?: string, error?: string) => {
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

export async function callCore<T>(operation: string, input: unknown): Promise<T> {
	const request = JSON.stringify(input);
	await (started ??= start());
	const id = nextId++;
	const output = await new Promise<string>((resolve, reject) => {
		pending.set(id, { resolve, reject });
		scope.coreCall(id, operation, request);
	});
	return JSON.parse(output) as T;
}
