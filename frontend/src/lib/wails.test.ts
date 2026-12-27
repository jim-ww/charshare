import { beforeEach, describe, expect, it, vi } from 'vitest';

type Result = [string, string];
let finish: (result: Result) => void;
const CoreCall = vi.fn((_id: string, _operation: string, _input: string) => new Promise<Result>((resolve) => (finish = resolve)));
const CoreCancel = vi.fn(async (_id: string) => true);
vi.mock('../../bindings/charshare/app', () => ({ CoreCall, CoreCancel }));

type Handler = (event: { data: unknown }) => void;
const handlers = new Set<Handler>();
const emit = (id: string, event: unknown) => handlers.forEach((h) => h({ data: { id, event: JSON.stringify(event) } }));
vi.mock('/wails/runtime.js', () => ({
	Events: {
		On(name: string, handler: Handler) {
			expect(name).toBe('core:event');
			handlers.add(handler);
			return () => handlers.delete(handler);
		}
	}
}));

const { coreCall } = await import('./wails');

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
		emit('other', 1);
		emit(id, { n: 2 });
		finish(['3', '']);
		expect(await call).toEqual(['3', '']);
		expect(events).toEqual([{ n: 2 }]);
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
