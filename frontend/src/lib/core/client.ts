/** Error returned by an operation, as opposed to the core being unavailable. */
export class CoreError extends Error {}

/** The core couldn't be loaded or stopped. The next call starts it again. */
export class CoreUnavailableError extends Error {}

type WorkerMessage =
	| { type: 'ready' }
	| { type: 'fatal'; message: string }
	| { type: 'result'; id: number; output?: string; error?: string };

interface Session {
	worker: Worker;
	ready: Promise<void>;
	pending: Map<number, { resolve(output: string): void; reject(error: Error): void }>;
}

export class CoreClient {
	#createWorker: () => Worker;
	#session: Session | null = null;
	#nextId = 0;

	constructor(createWorker: () => Worker) {
		this.#createWorker = createWorker;
	}

	/** Starts loading, or joins the load already in progress. */
	load(): Promise<void> {
		return (this.#session ??= this.#start()).ready;
	}

	async call<T>(operation: string, input: unknown): Promise<T> {
		const request = JSON.stringify(input);
		await this.load();
		const session = this.#session;
		if (!session) throw new CoreUnavailableError('core stopped');
		const id = this.#nextId++;
		const output = await new Promise<string>((resolve, reject) => {
			session.pending.set(id, { resolve, reject });
			session.worker.postMessage({ id, operation, input: request });
		});
		return JSON.parse(output) as T;
	}

	#start(): Session {
		const worker = this.#createWorker();
		const { promise: ready, resolve, reject } = newDeferred();
		const session: Session = { worker, ready, pending: new Map() };
		// load() may be called without anyone awaiting the result.
		ready.catch(() => {});

		const stop = (message: string) => {
			if (this.#session === session) this.#session = null;
			worker.terminate();
			const error = new CoreUnavailableError(message);
			reject(error);
			for (const request of session.pending.values()) request.reject(error);
			session.pending.clear();
		};

		worker.onmessage = ({ data }: MessageEvent<WorkerMessage>) => {
			if (data.type === 'ready') return resolve();
			if (data.type === 'fatal') return stop(data.message);
			const request = session.pending.get(data.id);
			session.pending.delete(data.id);
			if (data.error !== undefined) request?.reject(new CoreError(data.error));
			else request?.resolve(data.output ?? 'null');
		};
		worker.onerror = (event) => stop(event.message || 'core worker failed to start');
		return session;
	}
}

// Promise.withResolvers needs Safari 17.4.
function newDeferred() {
	let resolve!: () => void;
	let reject!: (error: Error) => void;
	const promise = new Promise<void>((res, rej) => {
		resolve = res;
		reject = rej;
	});
	return { promise, resolve, reject };
}
