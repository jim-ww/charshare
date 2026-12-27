import { describe, expect, it } from 'vitest';
import { CoreClient, CoreError, CoreUnavailableError } from './client';

class FakeWorker {
	onmessage: ((event: { data: unknown }) => void) | null = null;
	onerror: ((event: { message: string }) => void) | null = null;
	sent: { id: number; operation: string; input: string }[] = [];
	canceled: number[] = [];
	terminated = false;
	postMessage(message: FakeWorker['sent'][number] | { cancel: number }) {
		if ('cancel' in message) this.canceled.push(message.cancel);
		else this.sent.push(message);
	}
	terminate() {
		this.terminated = true;
	}
	emit(data: unknown) {
		this.onmessage?.({ data });
	}
}

function setup() {
	const workers: FakeWorker[] = [];
	const client = new CoreClient(() => {
		workers.push(new FakeWorker());
		return workers.at(-1) as unknown as Worker;
	});
	return { client, workers };
}

const settle = () => new Promise((resolve) => setTimeout(resolve));

describe('CoreClient', () => {
	it('starts one worker and holds calls until it is ready', async () => {
		const { client, workers } = setup();
		client.load();
		const call = client.call('a', { x: 1 });
		await settle();
		expect(workers).toHaveLength(1);
		expect(workers[0].sent).toEqual([]);
		workers[0].emit({ type: 'ready' });
		await settle();
		expect(workers[0].sent).toEqual([{ id: 0, operation: 'a', input: '{"x":1}' }]);
		workers[0].emit({ type: 'result', id: 0, output: '[2]' });
		expect(await call).toEqual([2]);
	});

	it('matches out-of-order results and errors to their calls', async () => {
		const { client, workers } = setup();
		const calls = Promise.allSettled([client.call('a', 0), client.call('b', 0)]);
		workers[0].emit({ type: 'ready' });
		await settle();
		workers[0].emit({ type: 'result', id: 1, error: 'bad' });
		workers[0].emit({ type: 'result', id: 0, output: '"first"' });
		const [a, b] = await calls;
		expect(a).toEqual({ status: 'fulfilled', value: 'first' });
		expect(b).toMatchObject({ status: 'rejected', reason: new CoreError('bad') });
	});

	it('rejects waiting calls when loading fails, then loads again on the next call', async () => {
		const { client, workers } = setup();
		const call = client.call('a', 0);
		workers[0].emit({ type: 'fatal', message: 'offline' });
		await expect(call).rejects.toBeInstanceOf(CoreUnavailableError);
		expect(workers[0].terminated).toBe(true);
		const retry = client.call('a', 0);
		workers[1].emit({ type: 'ready' });
		await settle();
		workers[1].emit({ type: 'result', id: workers[1].sent[0].id, output: '1' });
		expect(await retry).toBe(1);
	});

	it('rejects running calls when the worker crashes', async () => {
		const { client, workers } = setup();
		const call = client.call('a', 0);
		workers[0].emit({ type: 'ready' });
		await settle();
		workers[0].onerror?.({ message: 'crash' });
		await expect(call).rejects.toThrow('crash');
	});

	it('delivers events to their call, until it returns', async () => {
		const { client, workers } = setup();
		const events: unknown[] = [];
		const call = client.call('a', 0, { onEvent: (event: unknown) => events.push(event) });
		void client.call('b', 0);
		workers[0].emit({ type: 'ready' });
		await settle();
		workers[0].emit({ type: 'event', id: 1, event: '"other"' });
		workers[0].emit({ type: 'event', id: 0, event: '{"n":1}' });
		workers[0].emit({ type: 'result', id: 0, output: '2' });
		workers[0].emit({ type: 'event', id: 0, event: '"late"' });
		expect(await call).toBe(2);
		expect(events).toEqual([{ n: 1 }]);
	});

	it('waits for a canceled call to finish', async () => {
		const { client, workers } = setup();
		const controller = new AbortController();
		const kept = client.call('a', 0, { signal: controller.signal });
		const failed = client.call('b', 0, { signal: controller.signal });
		const done = client.call('c', 0, { signal: controller.signal });
		workers[0].emit({ type: 'ready' });
		await settle();
		workers[0].emit({ type: 'result', id: 2, output: '1' });
		await done;
		controller.abort();
		expect(workers[0].canceled).toEqual([0, 1]);
		workers[0].emit({ type: 'result', id: 0, output: '"partial"' });
		workers[0].emit({ type: 'result', id: 1, error: 'context canceled' });
		expect(await kept).toBe('partial');
		await expect(failed).rejects.toMatchObject({ name: 'AbortError' });
		await expect(client.call('d', 0, { signal: controller.signal })).rejects.toMatchObject({ name: 'AbortError' });
		expect(workers[0].sent).toHaveLength(3);
	});
});
