import { beforeEach, describe, expect, it, vi } from 'vitest';

type Result = [string, string];
let finish: (result: Result) => void;
const CoreCall = vi.fn((_id: string, _operation: string, _input: string, _listen: boolean) => new Promise<Result>((resolve) => (finish = resolve)));
const CoreCancel = vi.fn(async (_id: string) => true);
const waiting = new Map<string, string[]>();
const CoreEvents = vi.fn(async (id: string) => {
	const events = waiting.get(id) ?? null;
	waiting.delete(id);
	return events;
});
const credentials = {
	SecretServiceSet: vi.fn(async () => ''),
	SecretServiceDelete: vi.fn(async () => ''),
	SecretServiceSetRemembering: vi.fn(async () => '')
};
vi.mock('../../bindings/charshare/app', () => ({ CoreCall, CoreCancel, CoreEvents, ...credentials }));

type Handler = (event: { data: unknown }) => void;
const handlers = new Set<Handler>();
const report = (id: string, event: unknown) => waiting.set(id, [...(waiting.get(id) ?? []), JSON.stringify(event)]);
const emit = (id: string) => handlers.forEach((handler) => handler({ data: id }));
vi.mock('/wails/runtime.js', () => ({
	Events: {
		On(name: string, handler: Handler) {
			expect(name).toBe('core:event');
			handlers.add(handler);
			return () => handlers.delete(handler);
		}
	}
}));

const { coreCall, secretServiceRemember } = await import('./wails');

beforeEach(() => {
	CoreCall.mockClear();
	CoreCancel.mockClear();
});

async function startCall(options: Parameters<typeof coreCall>[2]) {
	const call = coreCall('ai.send', '1', options);
	await vi.waitFor(() => expect(CoreCall).toHaveBeenCalledOnce());
	return { call, id: CoreCall.mock.calls[0][0] };
}

describe('coreCall', () => {
	it('delivers only its own events, and stops listening when done', async () => {
		const events: unknown[] = [];
		const { call, id } = await startCall({ onEvent: (event: unknown) => events.push(event) });
		expect(CoreCall.mock.calls[0][3]).toBe(true);
		report('other', 1);
		emit('other');
		report(id, { n: 2 });
		report(id, { n: 3 });
		emit(id);
		await vi.waitFor(() => expect(events).toEqual([{ n: 2 }, { n: 3 }]));
		// The notice for the last one may come too late.
		report(id, { n: 4 });
		finish(['3', '']);
		expect(await call).toEqual(['3', '']);
		expect(events).toEqual([{ n: 2 }, { n: 3 }, { n: 4 }]);
		expect(handlers.size).toBe(0);
	});

	it('cancels until the call is found, and waits for its result', async () => {
		CoreCancel.mockResolvedValueOnce(false);
		const controller = new AbortController();
		const { call, id } = await startCall({ signal: controller.signal });
		controller.abort();
		await vi.waitFor(() => expect(CoreCancel).toHaveBeenCalledTimes(2));
		expect(CoreCancel).toHaveBeenCalledWith(id);
		finish(['"partial"', '']);
		expect(await call).toEqual(['"partial"', '']);
	});

	it('stops trying to cancel once the call has returned', async () => {
		CoreCancel.mockResolvedValue(false);
		const controller = new AbortController();
		const { call } = await startCall({ signal: controller.signal });
		controller.abort();
		finish(['', 'failed']);
		await call;
		const tries = CoreCancel.mock.calls.length;
		await new Promise((resolve) => setTimeout(resolve, 120));
		expect(CoreCancel.mock.calls.length).toBe(tries);
	});
});

it('stores the passphrase only if the user wants it, or forgets an older one', async () => {
	await secretServiceRemember('p', true);
	expect(credentials.SecretServiceSetRemembering).toHaveBeenLastCalledWith(true);
	expect(credentials.SecretServiceSet).toHaveBeenCalledExactlyOnceWith('p');
	expect(credentials.SecretServiceDelete).not.toHaveBeenCalled();
	await secretServiceRemember('q', false);
	expect(credentials.SecretServiceSetRemembering).toHaveBeenLastCalledWith(false);
	expect(credentials.SecretServiceSet).toHaveBeenCalledOnce();
	expect(credentials.SecretServiceDelete).toHaveBeenCalledOnce();
});
