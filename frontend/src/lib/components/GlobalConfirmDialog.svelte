<script lang="ts">
	import { getPendingConfirm, resolvePendingConfirm } from '$lib/state/confirmDialog.svelte';
	import ConfirmDialog from './ConfirmDialog.svelte';

	const pending = $derived(getPendingConfirm());
</script>

{#if pending}
	<ConfirmDialog
		open={true}
		title={pending.title}
		message={pending.message}
		confirmLabel={pending.confirmLabel}
		cancelLabel={pending.cancelLabel}
		danger={pending.danger}
		extraLabel={pending.extraLabel}
		onconfirm={() => resolvePendingConfirm('confirm')}
		oncancel={() => resolvePendingConfirm('cancel')}
		onextra={pending.extraLabel ? () => resolvePendingConfirm('extra') : undefined}
	/>
{/if}
