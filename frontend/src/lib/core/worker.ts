import { gunzipSync } from 'fflate';
import './gen/wasm_exec.js';
import wasmUrl from './gen/core.wasm.gz?url';

declare const Go: new () => { importObject: WebAssembly.Imports; run(instance: WebAssembly.Instance): Promise<void> };

const scope = globalThis as unknown as {
	coreCall(operation: string, input: string): { output?: string; error?: string };
	coreReady(): void;
};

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
	scope.coreReady = () => {
		onmessage = ({ data }: MessageEvent<{ id: number; operation: string; input: string }>) => {
			try {
				// A crashed Go program returns undefined; go.run settling reports it.
				const result = scope.coreCall(data.operation, data.input);
				if (result) postMessage({ type: 'result', id: data.id, ...result });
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
