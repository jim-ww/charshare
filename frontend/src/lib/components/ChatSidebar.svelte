<script lang="ts">
	import { page } from '$app/state';
	import { goto } from '$app/navigation';
	import { resolve } from '$app/paths';
	import type { ChatSummary, CharacterId } from '$lib/types';
	import type { CharacterDraft } from '$lib/types/character';
	import type { MessageRole } from '$lib/types/chat';
	import { firstImageUrl } from '$lib/types/media';
	import {
		getChats,
		deleteChat,
		renameChat,
		exportChat,
		describeMessageCount,
		addMessage,
		createChat,
		importChat,
		isChatsReady,
		loadChat
	} from '$lib/state/chats.svelte';
	import { resolveCharacter, ensureCharacterLoaded } from '$lib/state/characterCache.svelte';
	import { isCharactersReady } from '$lib/state/characters.svelte';
	import { getPersona, personaDisplayName, getSelectedPersonaId } from '$lib/state/personas.svelte';
	import { getMyProfile } from '$lib/state/auth.svelte';
	import { exportFile, safeFilename } from '$lib/export/download';
	import { buildShareUrl, buildSharedChatData } from '$lib/share/chatShare';
	import { copyLink } from '$lib/share/copyLink';
	import { notify } from '$lib/state/notifications.svelte';
	import { isWailsDesktop } from '$lib/wails';
	import CoreSpinner from '$lib/core/CoreSpinner.svelte';
	import Avatar from './Avatar.svelte';
	import ConfirmDialog from './ConfirmDialog.svelte';
	import PromptDialog from './PromptDialog.svelte';
	import ChatCharacterImage from './ChatCharacterImage.svelte';
	import ChatSiteImportPanel from './ChatSiteImportPanel.svelte';
	import { m } from '$lib/paraglide/messages.js';

	const chats = $derived(getChats());

	// Groups chats by character so a character with many conversations shows
	// one entry (most-recent first) with an expander, rather than flooding
	// the list with duplicates — see build-order design discussion. Groups
	// themselves are then ordered by their most recent activity (not
	// insertion order), so a character you just replied to jumps back to the
	// top of the list — but never interleaved with another character's chats
	// in between, unlike a flat sort of every chat individually would.
	const groups = $derived.by(() => {
		const byCharacter = new Map<CharacterId, ChatSummary[]>();
		for (const chat of chats) {
			const list = byCharacter.get(chat.character_id) ?? [];
			list.push(chat);
			byCharacter.set(chat.character_id, list);
		}
		for (const list of byCharacter.values()) {
			list.sort((a, b) => b.last_activity - a.last_activity);
		}
		return [...byCharacter.entries()].sort(
			([, a], [, b]) => b[0].last_activity - a[0].last_activity
		);
	});

	$effect(() => {
		if (!isCharactersReady()) return;
		for (const [characterId] of groups) {
			ensureCharacterLoaded(characterId);
		}
	});

	let expanded = $state<Record<CharacterId, boolean>>({});

	function toggle(characterId: CharacterId) {
		expanded = { ...expanded, [characterId]: !expanded[characterId] };
	}

	const activeId = $derived(page.params.id);
	const activeChat = $derived(chats.find((c) => c.id === activeId));
	const activeCharacter = $derived(
		activeChat ? resolveCharacter(activeChat.character_id) : undefined
	);

	function formatDate(time: number): string {
		return new Date(time).toLocaleString(undefined, { dateStyle: 'medium', timeStyle: 'short' });
	}

	let deleteTarget = $state<ChatSummary | null>(null);
	let renameTarget = $state<ChatSummary | null>(null);

	function handleDelete(chat: ChatSummary) {
		deleteTarget = chat;
	}

	async function confirmDelete() {
		if (!deleteTarget) return;
		const chat = deleteTarget;
		deleteTarget = null;
		if (activeId === chat.id) await goto(resolve('/chats'));
		await deleteChat(chat.id);
	}

	function handleRename(chat: ChatSummary) {
		renameTarget = chat;
	}

	async function confirmRename(name: string) {
		if (!renameTarget) return;
		const chat = renameTarget;
		renameTarget = null;
		if (name === chat.name) return;
		await renameChat(chat.id, name);
	}

	// Importing a chat (from a JSON file or a chat-site proxy capture, see
	// characters/[id]/+page.svelte for the same two options) always creates a
	// *new* chat for the target character rather than overwriting an existing
	// one — importTargetCharacterId just remembers which character's "⋮" menu
	// the user picked "Import chat" from, since the two hidden
	// inputs/dialogs below are shared across every group in the list rather
	// than duplicated per character.
	let importTargetCharacterId = $state<CharacterId | null>(null);
	let importFileInput = $state<HTMLInputElement>();
	let chatSiteImportPanel: ReturnType<typeof ChatSiteImportPanel> | undefined;

	function handleImportFromFile(characterId: CharacterId) {
		importTargetCharacterId = characterId;
		importFileInput?.click();
	}

	function handleImportFromSite(characterId: CharacterId) {
		importTargetCharacterId = characterId;
		void chatSiteImportPanel?.open();
	}

	async function handleImportFileChange(event: Event) {
		const characterId = importTargetCharacterId;
		const file = (event.target as HTMLInputElement).files?.[0];
		(event.target as HTMLInputElement).value = '';
		if (!characterId || !file) return;
		try {
			const chat = await importChat(characterId, await file.text(), getSelectedPersonaId(characterId) ?? null);
			await goto(resolve('/chats/[id]', { id: chat.id }));
		} catch (err) {
			notify(
				m.error_generic({ message: err instanceof Error ? err.message : String(err) }),
				{ kind: 'error', duration: 0 }
			);
		}
	}

	async function handleChatSiteImport(
		_draft: CharacterDraft,
		history: { role: MessageRole; content: string }[]
	) {
		const characterId = importTargetCharacterId;
		if (!characterId) return;
		const character = resolveCharacter(characterId);
		const chat = await createChat(characterId, character?.name ?? '', getSelectedPersonaId(characterId) ?? null);
		for (const message of history) {
			await addMessage(chat.id, message.role, message.content);
		}
		await goto(resolve('/chats/[id]', { id: chat.id }));
	}

	function handleExport(chat: ChatSummary) {
		return exportFile(() => exportChat(chat.id), `${safeFilename(chat.name, 'chat')}.json`);
	}

	async function handleShare(chat: ChatSummary) {
		const character = resolveCharacter(chat.character_id);
		if (!character) return;
		const persona = chat.persona_id ? getPersona(chat.persona_id) : undefined;
		const userName = persona ? personaDisplayName(persona) : (getMyProfile()?.username ?? null);
		let shareUrl: string;
		try {
			const data = buildSharedChatData(await loadChat(chat.id), character, userName);
			shareUrl = await buildShareUrl(data, resolve('/shared'));
		} catch (error) {
			notify(m.error_generic({ message: error instanceof Error ? error.message : String(error) }), { kind: 'error' });
			return;
		}
		await copyLink(shareUrl, m.chat_sidebar_share_link_copied());
	}
</script>

{#snippet chatActions(chat: ChatSummary)}
	<div class="dropdown dropdown-end">
		<button
			tabindex="0"
			class="btn btn-ghost btn-square btn-sm md:btn-xs"
			type="button"
			aria-label={m.chat_sidebar_more_options()}
		>
			⋮
		</button>
		<ul class="menu dropdown-content z-10 w-48 gap-0.5 rounded-box bg-base-200 p-2 shadow-lg md:menu-sm md:w-40 md:p-1">
			<li><button type="button" class="rounded-lg py-2.5 text-base md:py-1 md:text-sm" onclick={() => handleRename(chat)}>{m.chat_sidebar_rename()}</button></li>
			<li><button type="button" class="rounded-lg py-2.5 text-base md:py-1 md:text-sm" onclick={() => handleShare(chat)}>{m.chat_sidebar_share_link()}</button></li>
			<li><button type="button" class="rounded-lg py-2.5 text-base md:py-1 md:text-sm" onclick={() => handleExport(chat)}>{m.chat_sidebar_export()}</button></li>
			<li>
				<a class="rounded-lg py-2.5 text-base md:py-1 md:text-sm" href={resolve('/characters/[id]', { id: chat.character_id })}>{m.chat_sidebar_view_character()}</a>
			</li>
			<li>
				<a class="rounded-lg py-2.5 text-base md:py-1 md:text-sm" href={`${resolve('/chats/[id]', { id: chat.id })}?pick-character`}>{m.chat_sidebar_choose_character()}</a>
			</li>
			<li><button type="button" class="rounded-lg py-2.5 text-base md:py-1 md:text-sm" onclick={() => handleImportFromFile(chat.character_id)}>{m.char_detail_import_chat_from_file()}</button></li>
			{#if isWailsDesktop()}
				<li><button type="button" class="rounded-lg py-2.5 text-base md:py-1 md:text-sm" onclick={() => handleImportFromSite(chat.character_id)}>{m.char_detail_import_chat_from_site()}</button></li>
			{/if}
			<li><button type="button" class="rounded-lg py-2.5 text-base text-error md:py-1 md:text-sm" onclick={() => handleDelete(chat)}>{m.chat_sidebar_delete()}</button></li>
		</ul>
	</div>
{/snippet}

<aside
	class="{activeId
		? 'hidden'
		: 'flex w-full'} flex-col bg-base-100 md:flex md:w-80 md:shrink-0 md:border-r md:border-base-300"
>
	<div class="flex min-h-0 flex-1 flex-col gap-1 overflow-y-auto p-2">
		{#each groups as [characterId, characterChats] (characterId)}
		{@const character = resolveCharacter(characterId)}
		{@const latest = characterChats[0]}
		<div class="rounded-box" class:bg-base-200={activeId === latest.id && !expanded[characterId]}>
			<div class="group flex items-center gap-2 rounded-box p-1.5 hover:bg-base-200">
				<a href={resolve('/chats/[id]', { id: latest.id })} class="shrink-0">
					<Avatar
						name={character?.name ?? '?'}
						imageUrl={character && firstImageUrl(character.media)}
						class="w-9"
					/>
				</a>
				<a href={resolve('/chats/[id]', { id: latest.id })} class="min-w-0 flex-1">
					<div class="truncate text-base font-medium">
						{character?.name ?? m.chat_sidebar_unknown_character()}
					</div>
					{#if latest.name !== character?.name}
						<div class="truncate text-sm opacity-60">{latest.name}</div>
					{/if}
					<div class="truncate text-xs opacity-50">
						{describeMessageCount(latest)}
					</div>
				</a>
				{#if characterChats.length > 1}
					<button
						class="btn btn-xs btn-ghost shrink-0"
						type="button"
						onclick={() => toggle(characterId)}
						aria-label={m.chat_sidebar_show_other_conversations()}
					>
						{characterChats.length} {expanded[characterId] ? '▴' : '▾'}
					</button>
				{/if}
				<div class="shrink-0 opacity-100 md:opacity-0 md:group-hover:opacity-100">
					{@render chatActions(latest)}
				</div>
			</div>
			{#if expanded[characterId]}
				<ul class="ml-10 flex flex-col gap-0.5 pb-1">
					{#each characterChats as chat (chat.id)}
						<li>
							<div class="group flex items-center gap-1 rounded-box" class:bg-base-200={activeId === chat.id}>
								<a
									class="min-w-0 flex-1 truncate rounded-box px-2 py-1 text-sm hover:bg-base-200"
									href={resolve('/chats/[id]', { id: chat.id })}
								>
									{chat.name}
									<span class="block truncate text-xs opacity-50">
										{describeMessageCount(chat)} · {formatDate(chat.last_activity)}
									</span>
								</a>
								<div class="shrink-0 opacity-100 md:opacity-0 md:group-hover:opacity-100">
									{@render chatActions(chat)}
								</div>
							</div>
						</li>
					{/each}
				</ul>
			{/if}
		</div>
	{:else}
		{#if isChatsReady()}
			<p class="p-3 text-center text-sm opacity-60">{m.chat_sidebar_no_conversations()}</p>
		{:else}
			<CoreSpinner />
		{/if}
	{/each}
	</div>
	{#if activeChat && activeCharacter}
		<div class="w-full shrink-0 p-2">
			<ChatCharacterImage chat={activeChat} character={activeCharacter} />
		</div>
	{/if}
</aside>

<ConfirmDialog
	open={deleteTarget !== null}
	title={m.chat_sidebar_delete_title()}
	message={m.chat_sidebar_delete_message({ name: deleteTarget?.name ?? '' })}
	confirmLabel={m.chat_sidebar_delete_confirm()}
	danger
	onconfirm={confirmDelete}
	oncancel={() => (deleteTarget = null)}
>
	{#if deleteTarget}
		<p class="text-sm opacity-80">
			{m.chat_sidebar_delete_message_details({
				messages: describeMessageCount(deleteTarget),
				date: formatDate(deleteTarget.last_activity)
			})}
		</p>
	{/if}
</ConfirmDialog>

<PromptDialog
	open={renameTarget !== null}
	title={m.chat_sidebar_rename_title()}
	initialValue={renameTarget?.name ?? ''}
	confirmLabel={m.chat_sidebar_rename_confirm()}
	onconfirm={confirmRename}
	oncancel={() => (renameTarget = null)}
/>

<input
	bind:this={importFileInput}
	type="file"
	accept="application/json,.json"
	class="hidden"
	onchange={handleImportFileChange}
/>
<ChatSiteImportPanel bind:this={chatSiteImportPanel} onimport={handleChatSiteImport} />
