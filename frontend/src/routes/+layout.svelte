<script lang="ts">
	import { onMount } from 'svelte';
	import { page } from '$app/state';
	import { goto } from '$app/navigation';
	import { resolve } from '$app/paths';
	import { locales, localizeHref } from '$lib/paraglide/runtime';
	import './layout.css';
	import favicon from '$lib/assets/favicon.svg';
	import { initPreferences, getPreferences } from '$lib/state/preferences.svelte';
	import { initAuth } from '$lib/state/auth.svelte';
	import { initCharacters } from '$lib/state/characters.svelte';
	import { initSavedCharacters } from '$lib/state/savedCharacters.svelte';
	import { initChats } from '$lib/state/chats.svelte';
	import AiSetupDialog from '$lib/components/AiSetupDialog.svelte';
	import { isAiSetupOpen } from '$lib/state/aiSetup.svelte';
	import NavBar from '$lib/components/NavBar.svelte';
	import SettingsModal from '$lib/components/SettingsModal.svelte';
	import ImageViewerOverlay from '$lib/components/ImageViewerOverlay.svelte';
	import NotificationStack from '$lib/components/NotificationStack.svelte';
	import GlobalConfirmDialog from '$lib/components/GlobalConfirmDialog.svelte';
	import UnlockGate from '$lib/components/UnlockGate.svelte';
	import CoreSpinner from '$lib/core/CoreSpinner.svelte';
	import { CoreUnavailableError } from '$lib/core';
	import { openStorage, unlock } from '$lib/storage';
	import { isWailsDesktop, secretServiceGet } from '$lib/wails';
	import { m } from '$lib/paraglide/messages.js';
	import { markOpenModal } from '$lib/openModal';
	import { installWailsConsoleForward } from '$lib/wailsConsoleForward';

	let { children } = $props();

	// Nothing but the landing page renders before preferences are loaded.
	// Components query relays as soon as they mount, and must not fall back to
	// the default relays instead of the ones the user configured.
	let phase = $state<'opening' | 'failed' | 'locked' | 'ready'>('opening');
	let failure = $state('');
	const isLanding = $derived(page.route.id === '/');

	async function open() {
		phase = 'opening';
		try {
			let { locked } = await openStorage();
			if (locked) locked = !(await unlockWithSavedPassphrase());
			if (locked) phase = 'locked';
			else await start();
		} catch (error) {
			failure =
				error instanceof CoreUnavailableError
					? error.message
					: m.storage_open_failed({ message: error instanceof Error ? error.message : String(error) });
			phase = 'failed';
		}
	}

	async function unlockWithSavedPassphrase(): Promise<boolean> {
		if (!isWailsDesktop()) return false;
		try {
			const saved = await secretServiceGet();
			if (!saved) return false;
			await unlock(saved);
			return true;
		} catch {
			return false; // ask for it instead
		}
	}

	async function start() {
		await initPreferences();
		phase = 'ready';
		initAuth();
		initCharacters();
		initSavedCharacters();
		initChats();
	}

	async function handleUnlock() {
		try {
			await start();
		} catch (error) {
			failure = m.storage_open_failed({ message: error instanceof Error ? error.message : String(error) });
			phase = 'failed';
		}
	}

	onMount(() => {
		installWailsConsoleForward();
		markOpenModal();
		void open();
	});

	$effect(() => {
		document.documentElement.dataset.theme = getPreferences().theme;
	});

	const pageOrder = [resolve('/characters'), resolve('/chats')];

	function isEditableTarget(target: EventTarget | null) {
		if (!(target instanceof HTMLElement)) return false;
		const tag = target.tagName;
		return tag === "INPUT" || tag === "TEXTAREA" || target.isContentEditable;
	}

	function handleGlobalKeydown(event: KeyboardEvent) {
		if (event.key === "Tab" && event.ctrlKey) {
			if (event.altKey || event.metaKey) return;
			if (isEditableTarget(event.target)) return;

			const currentIndex = pageOrder.findIndex((href) =>
				page.url.pathname.startsWith(href),
			);

			event.preventDefault();
			if (currentIndex === -1) {
				goto(pageOrder[0]);
				return;
			}
			const step = event.shiftKey ? -1 : 1;
			const nextIndex =
				(currentIndex + step + pageOrder.length) % pageOrder.length;
			goto(pageOrder[nextIndex]);
			return;
		}

		if (
			event.altKey &&
			!event.ctrlKey &&
			!event.metaKey &&
			(event.key === "ArrowLeft" || event.key === "ArrowRight")
		) {
			if (isEditableTarget(event.target)) return;
			event.preventDefault();
			if (event.key === "ArrowLeft") {
				history.back();
			} else {
				history.forward();
			}
		}
	}
</script>

<svelte:head><link rel="icon" href={favicon} /></svelte:head>
<svelte:window onkeydown={handleGlobalKeydown} />
{#if phase === 'locked'}
	<UnlockGate onunlock={handleUnlock} />
{:else if phase === 'ready' || isLanding}
	<NavBar />
	{@render children()}
	{#if phase === 'ready'}
		<SettingsModal />
		{#if isAiSetupOpen()}<AiSetupDialog />{/if}
		<ImageViewerOverlay />
		<NotificationStack />
		<GlobalConfirmDialog />
	{/if}
{:else if phase === 'failed'}
	<div class="flex min-h-screen flex-col items-center justify-center gap-4 p-8 text-center text-sm" role="alert">
		<p>{failure}</p>
		<button class="btn btn-sm" type="button" onclick={open}>{m.core_retry()}</button>
	</div>
{:else}
	<div class="flex min-h-screen"><CoreSpinner /></div>
{/if}

<div style="display:none">
	{#each locales as locale}
		<a href={localizeHref(page.url.pathname, { locale })}>{locale}</a>
	{/each}
</div>
