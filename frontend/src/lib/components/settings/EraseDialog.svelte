<script lang="ts">
	import { eraseEverything, startOver } from '$lib/eraseEverything';
	import { getMyProfile, isAccountRegistered } from '$lib/state/auth.svelte';
	import { confirmDialog } from '$lib/state/confirmDialog.svelte';
	import { notify } from '$lib/state/notifications.svelte';
	import { isWailsDesktop } from '$lib/wails';
	import { m } from '$lib/paraglide/messages.js';
	import ConfirmDialog from '../ConfirmDialog.svelte';

	interface Props {
		open: boolean;
		onbackup: () => void;
		onclose: () => void;
	}

	let { open, onbackup, onclose }: Props = $props();

	let typed = $state('');
	let erasing = $state(false);
	$effect(() => {
		if (open) typed = '';
	});

	const message = $derived(
		[m.data_tab_erase_body(), m.data_tab_erase_models(), m.data_tab_erase_ai(), ...(isWailsDesktop() ? [m.data_tab_erase_terminal()] : [])].join(' ')
	);
	const confirmed = $derived(typed.trim().toLowerCase() === m.data_tab_erase_word().toLowerCase());

	async function handleErase() {
		if (!confirmed || erasing) return;
		erasing = true;
		try {
			const left = await eraseEverything();
			if (left.length > 0) {
				await confirmDialog({
					title: m.data_tab_erase_heading(),
					message: m.data_tab_erase_incomplete({ message: left.join(', ') })
				});
			}
			await startOver();
		} catch (error) {
			const message = error instanceof Error ? error.message : String(error);
			notify(m.data_tab_erase_failed({ message }), { kind: 'error', duration: 0 });
			onclose();
		} finally {
			erasing = false;
		}
	}
</script>

<ConfirmDialog
	{open}
	title={m.data_tab_erase_heading()}
	{message}
	confirmLabel={m.data_tab_erase_button()}
	danger
	confirmDisabled={!confirmed || erasing}
	onconfirm={handleErase}
	oncancel={onclose}
>
	<div class="flex flex-col gap-3 text-sm">
		<p class="opacity-80">{m.data_tab_erase_stays()}</p>
		{#if isAccountRegistered()}
			<p class="text-error">{m.data_tab_erase_account({ name: getMyProfile()?.username ?? '' })}</p>
			<button class="btn btn-sm btn-primary self-start" type="button" onclick={onbackup}>
				{m.account_tab_backup_current()}
			</button>
		{/if}
		<form
			onsubmit={(event) => {
				event.preventDefault();
				void handleErase();
			}}
		>
			<label class="flex flex-col gap-1">
				{m.data_tab_erase_type({ word: m.data_tab_erase_word() })}
				<input class="input input-bordered input-sm w-full" bind:value={typed} autocomplete="off" autocapitalize="off" />
			</label>
		</form>
	</div>
</ConfirmDialog>
