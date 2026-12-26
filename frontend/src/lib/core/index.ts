/** Access to the Go core: WASM in a worker on the web, a native call in Wails. */
import { coreCall, isWailsDesktop } from '$lib/wails';
import { CoreClient, CoreError } from './client';

export { CoreError, CoreUnavailableError } from './client';

const client = new CoreClient(
	() => new Worker(new URL('./worker.ts', import.meta.url), { type: 'module' })
);

/** Downloads and starts the core in the background, so later calls are instant. */
export function preloadCore(): void {
	if (!isWailsDesktop()) client.load().catch(() => {});
}

export async function callCore<T>(operation: string, input: unknown): Promise<T> {
	if (!isWailsDesktop()) return client.call<T>(operation, input);
	const [output, error] = await coreCall(operation, JSON.stringify(input));
	if (error) throw new CoreError(error);
	return JSON.parse(output) as T;
}
