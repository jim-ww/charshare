<script lang="ts">
	import { tick, untrack } from "svelte";
	import {
		closeSettings,
		getActiveSettingsTab,
		isSettingsOpen,
		setActiveSettingsTab,
		type SettingsTab,
	} from "$lib/state/settingsModal.svelte";
	import AccountTab from "./settings/AccountTab.svelte";
	import PersonasTab from "./settings/PersonasTab.svelte";
	import GeneralTab from "./settings/GeneralTab.svelte";
	import SoundTab from "./settings/SoundTab.svelte";
	import NetworkTab from "./settings/NetworkTab.svelte";
	import AiTab from "./settings/AiTab.svelte";
	import ContentTab from "./settings/ContentTab.svelte";
	import DataTab from "./settings/DataTab.svelte";
	import CommentsTab from "./settings/CommentsTab.svelte";
	import { m } from '$lib/paraglide/messages.js';

	const tabs: { id: SettingsTab; label: string }[] = [
		{ id: "account", label: m.settings_tab_account() },
		{ id: "personas", label: m.settings_tab_personas() },
		{ id: "general", label: m.settings_tab_general() },
		{ id: "sound", label: m.settings_tab_sound() },
		{ id: "network", label: m.settings_tab_network() },
		{ id: "ai", label: m.settings_tab_ai() },
		{ id: "content", label: m.settings_tab_content() },
		{ id: "comments", label: m.settings_tab_comments() },
		{ id: "data", label: m.settings_tab_data() },
	];

	let dialogEl: HTMLDialogElement | undefined;
	let tabsEl: HTMLElement | undefined;
	let detailEl: HTMLElement | undefined;
	const open = $derived(isSettingsOpen());
	const activeTab = $derived(getActiveSettingsTab());
	const activeTabLabel = $derived(
		tabs.find((tab) => tab.id === activeTab)?.label ?? "",
	);

	// Mobile-only: drill-down between the section list and the section detail,
	// like the stock Android Settings app. Ignored at `sm:` and up, where both
	// the sidebar and the detail pane are always shown side by side.
	//
	// A caller that passed an explicit target tab to openSettings() (gating a
	// publish/comment attempt on Account, say) wants that tab's content right
	// away, not a second tap behind the section list — but the plain nav-bar
	// entry point (openSettings() with no tab) has nothing to jump to, so it
	// opens on the list instead.
	let mobileView = $state<"list" | "detail">("list");

	$effect(() => {
		if (open) {
			dialogEl?.showModal();
			untrack(() => (mobileView = activeTab ? "detail" : "list"));
			void tick().then(focusContent);
		} else {
			dialogEl?.close();
		}
	});

	/** Focuses the open section in the list, or on phones, where only one of
	 *  both is shown, the section itself, instead of the button to close. */
	function focusContent() {
		const tab = tabsEl?.querySelector<HTMLElement>(".menu-active") ?? tabsEl?.querySelector("button");
		(tab?.offsetParent ? tab : detailEl)?.focus();
	}

	function selectTab(tab: SettingsTab) {
		setActiveSettingsTab(tab);
		mobileView = "detail";
	}
</script>

<dialog bind:this={dialogEl} class="modal modal-bottom sm:modal-middle" onclose={closeSettings}>
	<div
		class="modal-box flex max-h-[92dvh] w-full max-w-2xl flex-col gap-0 rounded-b-none rounded-t-2xl p-0 pb-[env(safe-area-inset-bottom)] sm:h-[38rem] sm:rounded-2xl sm:pb-0"
	>
		<div
			class="flex shrink-0 items-stretch border-b border-base-300 sm:hidden"
		>
			{#if mobileView === "detail"}
				<button
					class="btn btn-ghost flex h-auto w-full items-center justify-start gap-2 rounded-none px-4 py-3 text-left"
					type="button"
					aria-label={m.settings_back()}
					onclick={() => (mobileView = "list")}
				>
					<span class="text-lg">‹</span>
					<span class="flex-1 truncate text-sm font-semibold">
						{activeTabLabel}
					</span>
				</button>
			{:else}
				<button
					class="btn btn-ghost grid h-auto w-full grid-cols-[2rem_1fr_2rem] items-center rounded-none px-4 py-3"
					type="button"
					aria-label={m.settings_close()}
					onclick={closeSettings}
				>
					<span></span>
					<span class="text-center text-sm font-semibold">{m.settings_heading()}</span>
					<span class="justify-self-end text-lg">✕</span>
				</button>
			{/if}
		</div>
		<div class="flex min-h-0 flex-1 sm:flex-row">
			<ul
				bind:this={tabsEl}
				class="menu w-full shrink-0 flex-col gap-1 overflow-y-auto p-2 sm:flex sm:w-40 sm:border-r sm:border-base-300 sm:p-3 {mobileView ===
				'list'
					? 'flex'
					: 'hidden'}"
			>
				{#each tabs as tab (tab.id)}
					<li>
						<button
							type="button"
							class:menu-active={activeTab ===
								tab.id}
							onclick={() => selectTab(tab.id)}
						>
							<span class="flex-1">{tab.label}</span>
							<span class="opacity-40 sm:hidden">›</span>
						</button>
					</li>
				{/each}
			</ul>
			<div
				bind:this={detailEl}
				tabindex="-1"
				class="flex-1 overflow-y-auto p-4 outline-none sm:block {mobileView ===
				'detail'
					? 'block'
					: 'hidden'}"
			>
				{#if activeTab === "account"}
					<AccountTab />
				{:else if activeTab === "personas"}
					<PersonasTab />
				{:else if activeTab === "general"}
					<GeneralTab />
				{:else if activeTab === "sound"}
					<SoundTab />
				{:else if activeTab === "network"}
					<NetworkTab />
				{:else if activeTab === "ai"}
					<AiTab />
				{:else if activeTab === "content"}
					<ContentTab />
				{:else if activeTab === "comments"}
					<CommentsTab />
				{:else if activeTab === "data"}
					<DataTab />
				{:else}
					<p class="opacity-60">{m.settings_select_section()}</p>
				{/if}
			</div>
		</div>
	</div>
	<form method="dialog" class="modal-backdrop">
		<button aria-label={m.settings_close()}>{m.settings_close_label()}</button>
	</form>
</dialog>
