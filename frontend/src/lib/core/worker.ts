import { gunzipSync } from 'fflate';
import { coreModels } from './models';
import { browserStorage, coreCrypto, type CoreStorage } from './platform';
import './gen/wasm_exec.js';
import wasmUrl from './gen/core.wasm.gz?url';

declare const Go: new () => { importObject: WebAssembly.Imports; run(instance: WebAssembly.Instance): Promise<void> };

const scope = globalThis as unknown as {
	coreCall(id: string, operation: string, input: string): void;
	coreCancel(id: string): void;
	coreEvent(id: string, event: string): void;
	coreReply(id: string, output?: string, error?: string): void;
	coreReady(): void;
	coreStorage: CoreStorage;
	coreCrypto: typeof coreCrypto;
	coreModels: typeof coreModels;
};

const DOWNLOAD_ATTEMPTS = 3;

async function load(imports: WebAssembly.Imports): Promise<WebAssembly.Instance> {
	for (let attempt = 1; ; attempt++) {
		try {
			const response = await fetch(wasmUrl);
			if (!response.ok || !response.body) throw new Error(`HTTP ${response.status}`);
			return await compile(response.body, imports);
		} catch (error) {
			if (attempt === DOWNLOAD_ATTEMPTS) throw error;
			await new Promise((resolve) => setTimeout(resolve, 500 * 2 ** attempt));
		}
	}
}

/** Compiles the file while it arrives, where possible. Safari before 16.4 has no
 *  DecompressionStream. */
async function compile(body: ReadableStream<Uint8Array<ArrayBuffer>>, imports: WebAssembly.Imports): Promise<WebAssembly.Instance> {
	const reader = body.getReader();
	const { value: start = new Uint8Array() } = await reader.read();
	const rest = new ReadableStream<Uint8Array<ArrayBuffer>>({
		start: (controller) => controller.enqueue(start),
		async pull(controller) {
			const { done, value } = await reader.read();
			if (done) controller.close();
			else controller.enqueue(value);
		}
	});
	// Some hosts label the file as gzip-encoded, so the browser has already
	// unpacked it.
	const packed = start[0] === 0x1f && start[1] === 0x8b;
	const wasm = (stream: ReadableStream) => new Response(stream, { headers: { 'content-type': 'application/wasm' } });
	if (!packed) return (await WebAssembly.instantiateStreaming(wasm(rest), imports)).instance;
	if (typeof DecompressionStream === 'function') {
		return (await WebAssembly.instantiateStreaming(wasm(rest.pipeThrough(new DecompressionStream('gzip'))), imports)).instance;
	}
	const bytes = gunzipSync(new Uint8Array(await new Response(rest).arrayBuffer()));
	return (await WebAssembly.instantiate(bytes, imports)).instance;
}

function fail(error: unknown): void {
	postMessage({ type: 'fatal', message: error instanceof Error ? error.message : String(error) });
}

async function start(): Promise<void> {
	const go = new Go();
	const instance = await load(go.importObject);
	scope.coreStorage = browserStorage();
	scope.coreCrypto = coreCrypto;
	scope.coreModels = coreModels;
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
