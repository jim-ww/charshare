/** Runs language models in the browser, for the core's worker. Answers the same
 *  requests as Ollama, so that the core needs to know only one kind of them. */
import type { ChatCompletionChunk, Model, Wllama } from '@wllama/wllama';
import wasmUrl from '@wllama/wllama/esm/wasm/wllama.wasm?url';
import compatWasmUrl from '@wllama/wllama-compat/wasm/wllama.wasm?url';

const HUGGING_FACE = 'https://huggingface.co';
const MAX_WITHOUT_GPU = 4e9; // in bytes, more needs a page that is cross-origin isolated
const MAX_DELAY = 2 ** 31 - 1; // of setTimeout

/** The parts that the core sends, see ollamaRequest in core/ai/provider.go. */
interface ChatRequest {
	model: string;
	messages: { role: 'system' | 'user' | 'assistant'; content: string }[];
	keep_alive: string; // minutes, like "10m"
	think?: boolean;
	options: {
		temperature: number;
		top_k: number;
		top_p: number;
		min_p: number;
		repeat_penalty: number;
		num_predict: number;
		num_ctx: number;
	};
}

interface Loaded {
	key: string;
	model: string;
	engine: Wllama;
}

class RequestError extends Error {
	status: number;
	constructor(status: number, message: string) {
		super(message);
		this.status = status;
	}
}

let loaded: Loaded | null = null;
let unloading: ReturnType<typeof setTimeout> | undefined;

// One at a time, as there's only memory for one model.
let last: Promise<unknown> = Promise.resolve();
function inTurn<T>(work: () => Promise<T>): Promise<T> {
	const result = last.then(work);
	last = result.catch(() => {});
	return result;
}

interface Adapter {
	info?: { isFallbackAdapter?: boolean };
	isFallbackAdapter?: boolean; // in older browsers
}

/** Not true for browsers that only imitate one, which is slower than without. */
async function hasGpu(): Promise<boolean> {
	try {
		const { gpu } = navigator as Navigator & { gpu?: { requestAdapter(): Promise<Adapter | null> } };
		const adapter = await gpu?.requestAdapter();
		return Boolean(adapter) && !(adapter?.info?.isFallbackAdapter ?? adapter?.isFallbackAdapter);
	} catch {
		return false;
	}
}

async function newEngine(): Promise<Wllama> {
	const { LoggerWithoutDebug, Wllama } = await import('@wllama/wllama');
	const engine = new Wllama({ default: wasmUrl }, { logger: LoggerWithoutDebug, suppressNativeLog: true });
	engine.setCompat({ wasm: compatWasmUrl }); // for Safari, instead of one from a CDN
	return engine;
}

/** Whether anything was ever downloaded, without loading what runs it. */
async function hasFiles(): Promise<boolean> {
	try {
		await (await navigator.storage.getDirectory()).getDirectoryHandle('cache');
		return true;
	} catch {
		return false;
	}
}

async function downloaded(): Promise<Model[]> {
	return (await hasFiles()) ? (await newEngine()).modelManager.getModels() : [];
}

/** Splits a name like "hf.co/user/repo:Q4_K_M". */
export function parseName(name: string): { repo: string; quant: string } | null {
	const match = /^(?:https?:\/\/)?(?:hf\.co|huggingface\.co)\/([\w.-]+\/[\w.-]+?)(?::([\w.-]+))?$/.exec(name.trim());
	return match && { repo: match[1], quant: match[2] ?? 'Q4_K_M' };
}

/** The opposite, for the address of a file. */
export function nameOf(url: string): string {
	const match =
		/^https:\/\/huggingface\.co\/([^/]+\/[^/]+)\/resolve\/[^/]+\/(?:.*[-./])?((?:I?Q\d|BF16|F16|F32)\w*)(?:-\d{5}-of-\d{5})?\.gguf$/i.exec(url);
	return match ? `hf.co/${match[1]}:${match[2]}` : url;
}

const isFile = (name: string) => /^https:\/\/\S+\.gguf$/.test(name.trim());
const sameName = (a: string, b: string) => a.toLowerCase() === b.toLowerCase();

async function find(name: string): Promise<Model> {
	const parsed = parseName(name);
	const wanted = parsed ? `hf.co/${parsed.repo}:${parsed.quant}` : name.trim();
	const model = (await downloaded()).find(({ url }) => sameName(nameOf(url), wanted) || url === wanted);
	if (!model) throw new RequestError(404, `model '${name}' not found`);
	return model;
}

/** Where to download a model from. */
async function source(name: string, signal: AbortSignal): Promise<string> {
	if (isFile(name)) return name.trim();
	const parsed = parseName(name);
	if (!parsed) throw new RequestError(400, `model '${name}' not found: names here look like hf.co/user/repository:Q4_K_M`);
	const response = await fetch(`${HUGGING_FACE}/api/models/${parsed.repo}/tree/main?recursive=true`, { signal });
	if (!response.ok) throw new RequestError(404, `model '${name}' not found on Hugging Face`);
	const files: { path: string }[] = await response.json();
	const file = files
		.map(({ path }) => `${HUGGING_FACE}/${parsed.repo}/resolve/main/${path}`)
		.filter((url) => !/mmproj/i.test(url) && sameName(nameOf(url), `hf.co/${parsed.repo}:${parsed.quant}`))
		.sort()[0];
	if (!file) throw new RequestError(404, `model '${name}' not found on Hugging Face`);
	return file;
}

/** A response with a JSON object per line, which `write` sends as they come.
 *  Errors become the last one, as the status is sent by then. */
function lines(write: (send: (line: object) => void) => Promise<void>): Response {
	const encoder = new TextEncoder();
	return new Response(
		new ReadableStream({
			async start(controller) {
				const send = (line: object) => {
					try {
						controller.enqueue(encoder.encode(`${JSON.stringify(line)}\n`));
					} catch {
						// nobody reads it anymore
					}
				};
				// Not awaited, as nothing can be read before this returns.
				void write(send)
					.catch((error) => send({ error: messageOf(error) }))
					.then(() => controller.close())
					.catch(() => {}); // already canceled
			}
		})
	);
}

const messageOf = (error: unknown) => (error instanceof Error ? error.message : String(error)) || 'unknown error';
const json = (value: unknown, status = 200) => new Response(JSON.stringify(value), { status });

async function pull(name: string, signal: AbortSignal): Promise<Response> {
	const url = await source(name, signal);
	return lines(async (send) => {
		const engine = await newEngine();
		const abort = new AbortController();
		const stop = () => abort.abort(signal.reason);
		signal.addEventListener('abort', stop);
		if (signal.aborted) stop();
		let checked = false;
		let full: Error | null = null;
		try {
			await engine.modelManager.getModelOrDownload(
				{ url },
				{
					signal: abort.signal,
					progressCallback: ({ loaded: completed, total }) => {
						send({ status: 'pulling', digest: url, total, completed });
						if (checked || !total) return;
						checked = true;
						void spaceMissing(total - completed).then((missing) => {
							if (!missing) return;
							full = new Error(`not enough space in the browser, ${Math.ceil(missing / 1e6)} MB more are needed`);
							abort.abort(full);
						});
					}
				}
			);
		} catch (error) {
			throw full ?? error;
		} finally {
			signal.removeEventListener('abort', stop);
		}
		send({ status: 'success' });
	});
}

async function spaceMissing(size: number): Promise<number> {
	const { quota, usage } = await navigator.storage.estimate();
	return quota === undefined ? 0 : Math.max(0, size - (quota - (usage ?? 0)));
}

async function unload(): Promise<void> {
	clearTimeout(unloading);
	const engine = loaded?.engine;
	loaded = null;
	await engine?.exit();
}

/** Gets the model into memory, unless it's there already. */
async function load(model: Model, contextSize: number): Promise<Wllama> {
	const key = `${model.url} ${contextSize}`;
	if (loaded?.key === key) return loaded.engine;
	await unload();
	const settings = { n_ctx: contextSize || undefined, n_parallel: 1 };
	const withoutGpu = { ...settings, n_gpu_layers: 0 };
	const gpu = await hasGpu();
	let engine = await newEngine();
	try {
		await engine.loadModel(model, gpu ? settings : withoutGpu);
	} catch (error) {
		await engine.exit();
		if (!gpu) throw error;
		if (model.size > MAX_WITHOUT_GPU && !crossOriginIsolated) {
			console.warn(error);
			throw new Error('the graphics card could not load this model, probably because it has too little memory. Choose a smaller model', { cause: error });
		}
		// The GPU may have too little memory.
		console.warn('The model runs without the GPU:', error);
		engine = await newEngine();
		await engine.loadModel(model, withoutGpu);
	}
	loaded = { key, model: model.url, engine };
	return engine;
}

async function chat(request: ChatRequest, signal: AbortSignal): Promise<Response> {
	const model = await find(request.model);
	return lines((send) =>
		inTurn(async () => {
			signal.throwIfAborted();
			clearTimeout(unloading);
			const { options } = request;
			const engine = await load(model, options.num_ctx);
			let reason = 'stop';
			try {
				signal.throwIfAborted();
				await engine.createChatCompletion({
					messages: request.messages,
					stream: true,
					abortSignal: signal,
					max_tokens: options.num_predict,
					temperature: options.temperature,
					top_k: options.top_k,
					top_p: options.top_p,
					min_p: options.min_p,
					penalty_repeat: options.repeat_penalty,
					cache_prompt: true,
					...(request.think === false && { chat_template_kwargs: { enable_thinking: false } }),
					onData: ({ choices }: ChatCompletionChunk) => {
						const content = choices[0]?.delta?.content;
						if (content) send({ message: { role: 'assistant', content }, done: false });
						reason = choices[0]?.finish_reason ?? reason;
					}
				});
			} catch (error) {
				// What is left of it may not work anymore.
				if (!signal.aborted) await unload();
				throw error;
			} finally {
				const delay = Math.min(parseFloat(request.keep_alive) * 60_000, MAX_DELAY);
				if (loaded) unloading = setTimeout(() => void inTurn(unload), delay);
			}
			send({ message: { role: 'assistant', content: '' }, done: true, done_reason: reason });
		})
	);
}

async function remove(name: string): Promise<Response> {
	const model = await find(name);
	await inTurn(async () => {
		if (loaded?.model === model.url) await unload();
		await model.remove();
	});
	return json({});
}

interface FetchOptions {
	body?: string;
	signal: AbortSignal;
}

export const coreModels = {
	/** Without a GPU, models take very long to answer. */
	status: async () => ({ slow: !(await hasGpu()), erasable: (await downloaded()).length > 0 }),

	async fetch(address: string, { body, signal }: FetchOptions): Promise<Response> {
		const request = body ? JSON.parse(body) : {};
		try {
			switch (address.slice(address.indexOf(':') + 1)) {
				case '/api/tags':
					return json({ models: (await downloaded()).map(({ url }) => ({ name: nameOf(url) })) });
				case '/api/show':
					await find(request.model);
					return json({});
				case '/api/pull':
					return await pull(request.model, signal);
				case '/api/chat':
					return await chat(request, signal);
				case '/api/delete':
					return await remove(request.model);
			}
			throw new RequestError(404, 'not found');
		} catch (error) {
			if (signal.aborted) throw error;
			return json({ error: messageOf(error) }, error instanceof RequestError ? error.status : 500);
		}
	},

	/** Deletes all models. */
	async erase(): Promise<void> {
		await inTurn(unload);
		if (await hasFiles()) await (await newEngine()).modelManager.clear();
	}
};
