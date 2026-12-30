// Safari has no requestIdleCallback.
const whenIdle = globalThis.requestIdleCallback ?? ((run: () => void) => setTimeout(run, 30));
const cancelIdle = globalThis.cancelIdleCallback ?? clearTimeout;

/** How many items of a long list to render: a first few right away, then the
 *  others while the browser has nothing else to do. They all end up in the page,
 *  so that searching in it and screen readers find them. */
export function renderInSteps(total: () => number, first: number, step: number): { readonly count: number } {
	let count = $state(first);
	$effect(() => {
		// One step more than needed, so that new items don't push out others.
		if (count >= total() + step) return;
		const id = whenIdle(() => (count += step));
		return () => cancelIdle(id);
	});
	return {
		get count() {
			return count;
		}
	};
}
