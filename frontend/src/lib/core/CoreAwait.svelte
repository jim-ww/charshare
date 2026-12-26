<script lang="ts" generics="T">
	import type { Snippet } from 'svelte';
	import { m } from '$lib/paraglide/messages.js';
	import { CoreUnavailableError } from '$lib/core';
	import CoreSpinner from './CoreSpinner.svelte';

	/** Renders the result of a core call. Shows a spinner while the core is
	 *  still loading, and a retry button if it can't be loaded. */
	let { run, children, failed }: { run: () => Promise<T>; children: Snippet<[T]>; failed: Snippet<[unknown]> } =
		$props();

	let attempt = $state(0);
	const result = $derived.by(() => {
		void attempt;
		return run();
	});
</script>

{#await result}
	<CoreSpinner />
{:then value}
	{@render children(value)}
{:catch error}
	{#if error instanceof CoreUnavailableError}
		<div class="flex flex-1 flex-col items-center justify-center gap-4 p-8 text-sm" role="alert">
			<p>{m.core_load_failed()}</p>
			<button class="btn btn-sm" type="button" onclick={() => attempt++}>{m.core_retry()}</button>
		</div>
	{:else}
		{@render failed(error)}
	{/if}
{/await}
