<script lang="ts">
	import { m } from '$lib/paraglide/messages.js';
</script>

<div class="core-pending flex flex-1 items-center justify-center p-8" role="status">
	<span class="loading loading-spinner loading-lg" aria-label={m.core_loading()}></span>
</div>

<style>
	/* Don't flash a spinner when the core is already running. */
	.core-pending {
		animation: core-appear 0s 150ms both;
	}
	@keyframes core-appear {
		from {
			visibility: hidden;
		}
	}
</style>
