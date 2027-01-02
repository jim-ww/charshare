<script lang="ts">
	import { formatSize, getSetupJob } from '$lib/state/aiSetup.svelte';
	import { m } from '$lib/paraglide/messages.js';

	const job = $derived(getSetupJob());
	const progress = $derived(job?.progress);
	const label = $derived(job?.kind === 'engine' ? m.ai_setup_getting_engine() : m.ai_setup_getting_model());
	// What comes after the download isn't measured.
	const finishing = $derived(!!progress && progress.total > 0 && progress.done >= progress.total);
</script>

{#if job && job.kind !== 'other'}
	<div class="flex flex-col gap-1 text-sm">
		<p class="font-semibold">{label}</p>
		{#if progress && progress.total > 0 && !finishing}
			<progress class="progress progress-primary w-full" aria-label={label} value={progress.done} max={progress.total}></progress>
			<p class="flex justify-between opacity-70">
				<span>{m.ai_setup_progress({ done: formatSize(progress.done), total: formatSize(progress.total) })}</span>
				<span>{Math.floor((progress.done / progress.total) * 100)}%</span>
			</p>
		{:else}
			<progress class="progress progress-primary w-full" aria-label={label}></progress>
			<p class="opacity-70">{finishing ? m.ai_setup_preparing() : m.ai_setup_starting()}</p>
		{/if}
	</div>
{/if}
