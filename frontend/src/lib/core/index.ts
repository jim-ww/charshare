/** Access to the Go core: WASM in a worker on the web, a native call in Wails. */
import { coreCall, isWailsDesktop } from '$lib/wails';
import { m } from '$lib/paraglide/messages.js';
import { CoreClient, CoreError, CoreUnavailableError, newAbortError, type CallOptions } from './client';

export { CoreError, CoreUnavailableError } from './client';

const client = new CoreClient(
	() => new Worker(new URL('./worker.ts', import.meta.url), { type: 'module' })
);

export async function callCore<T, E = never>(
	operation: string,
	input: unknown,
	options: CallOptions<E> = {}
): Promise<T> {
	if (!isWailsDesktop()) {
		try {
			return await client.call<T, E>(operation, input, options);
		} catch (error) {
			if (!(error instanceof CoreUnavailableError)) throw error;
			throw new CoreUnavailableError(m.core_load_failed(), { cause: error });
		}
	}
	if (options.signal?.aborted) throw newAbortError();
	const [output, error] = await coreCall(operation, JSON.stringify(input), options);
	if (error && options.signal?.aborted) throw newAbortError();
	if (error) throw new CoreError(error);
	return JSON.parse(output) as T;
}
