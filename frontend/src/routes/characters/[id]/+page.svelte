<script lang="ts">
	import { untrack } from "svelte";
	import { page } from "$app/state";
	import { goto } from "$app/navigation";
	import { resolve } from "$app/paths";
	import { exportFile, safeFilename } from '$lib/export/download';
	import { MAX_COMMENT_LENGTH, type Character, type Comment } from "$lib/types";
	import { followCharacter, getCharacter, resolveCharacter } from "$lib/state/characterCache.svelte";
	import {
		getCurrentUser,
		isAccountRegistered,
	} from "$lib/state/auth.svelte";
	import { notify, notifyError } from "$lib/state/notifications.svelte";
	import { openAccountSettings } from "$lib/state/settingsModal.svelte";
	import { confirmDialog, confirmDialogWithExtra } from "$lib/state/confirmDialog.svelte";
	import { languageName } from "$lib/languages";
	import { characterTokens } from "$lib/ai/tokens.svelte";
	import {
		deleteMyCharacter,
		exportCharacter,
		exportCharacterAsPng,
		forkCharacter,
		getMyCharacters,
		isCharacterInMyCharacters,
		isCharacterLocalOnly,
		isKeepPublished,
		publishMyCharacter,
		restoreMyCharacter,
		setCharacterKeepPublished,
		isCharactersReady,
	} from "$lib/state/characters.svelte";
	import {
		getSavedCharacter,
		isCharacterSaved,
		saveCharacterLocally,
		unsaveCharacter,
		isSavedCharactersReady,
	} from "$lib/state/savedCharacters.svelte";
	import {
		addMessage,
		chatLastMessageAt,
		createChat,
		deleteChat,
		describeMessageCount,
		getChats,
		importChat,
		initChats,
		isChatsReady,
	} from "$lib/state/chats.svelte";
	import type { MessageRole } from "$lib/types/chat";
	import type { CharacterDraft } from "$lib/types/character";
	import ChatSiteImportPanel from "$lib/components/ChatSiteImportPanel.svelte";
	import { isWailsDesktop } from "$lib/wails";
	import { buildCharacterUrl } from "$lib/share/chatShare";
	import { copyLink } from "$lib/share/copyLink";
	import {
		addComment,
		getCommentsError,
		getCommentsFor,
		isLoadingComments,
		loadComments,
		removeComment,
	} from "$lib/state/comments.svelte";
	import {
		hideComment,
		getPreferences,
		isCommentHidden,
		unhideComment,
	} from "$lib/state/preferences.svelte";
	import {
		followAuthor,
		isAuthorFollowed,
		loadFollowedAuthors,
		unfollowAuthor,
	} from "$lib/state/contacts.svelte";
	import {
		getLikeCount,
		isLiked,
		loadLikes,
		toggleLike,
	} from "$lib/state/reactions.svelte";
	import { getProfile } from "$lib/profiles";
	import CharacterImageViewer from "$lib/components/CharacterImageViewer.svelte";
	import PersonaSelectorButton from "$lib/components/PersonaSelectorButton.svelte";
	import UserProfileModal from "$lib/components/UserProfileModal.svelte";
	import ConfirmDialog from "$lib/components/ConfirmDialog.svelte";
	import {
		getSelectedPersonaId,
		initPersonas,
	} from "$lib/state/personas.svelte";
	import { m } from '$lib/paraglide/messages.js';

	const id = $derived(page.params.id as string);

	let character = $state<Character | null>(null);
	let imageExpanded = $state(false);
	let imageIndex = $state(0);
	let notFound = $state(false);
	let newComment = $state("");
	let posting = $state(false);
	let showHiddenComments = $state(false);
	let commentDeleteTarget = $state<Comment | null>(null);
	let authorNames = $state<Record<string, string>>({});
	let replyingToCommentId = $state<string | null>(null);
	let replyingToTargetId = $state<string | null>(null);
	let replyDraft = $state("");
	let replyError = $state<string | null>(null);

	const counted = characterTokens(() => character);
	const tokens = $derived(counted.current);
	const localOnly = $derived(isCharacterLocalOnly(id));
	const liked = $derived(character ? isLiked(character.id) : false);
	const likeCount = $derived(character ? getLikeCount(character.id) : null);

	// Whether any relay has the character. If not, unsaving it can't be undone.
	let reachable = $state(true);

	$effect(() => {
		const currentId = id;
		reachable = true;
		// Loading either starts over. Later changes to them don't, as they
		// arrive here too.
		void (isCharactersReady() && isSavedCharactersReady());
		const local = untrack(() => resolveCharacter(currentId)) ?? null;
		character = local;
		notFound = false;

		if (localOnly) {
			untrack(() => void initChats());
			return;
		}

		const unsubscribe = untrack(() =>
			followCharacter(currentId, (published) => {
				reachable = published !== null;
				if (published) character = published;
				notFound = !character;
			}),
		);
		untrack(() => {
			void initChats();
			void loadComments(currentId);
			loadLikes(currentId).catch((error) => console.warn("Could not load the likes:", error));
			void loadFollowedAuthors();
		});
		return unsubscribe;
	});

	const comments = $derived(getCommentsFor(id));
	const blockedComments = $derived(comments.filter((comment) => comment.blocked).length);
	let showBlockedComments = $state(false);
	const isShown = (comment: Comment) =>
		(showBlockedComments || !comment.blocked) && (showHiddenComments || !isCommentHidden(comment.id));
	const repliesTo = (comment: Comment) => comments.filter((c) => c.parent_id === comment.id && isShown(c));

	// Which comments are by blocked people changes when the user blocks someone.
	$effect(() => {
		const blocked = getPreferences().blockedAuthors;
		if (untrack(() => comments.some((c) => c.blocked !== (blocked.includes(c.author) && c.author !== getCurrentUser())))) {
			untrack(() => void loadComments(id));
		}
	});
	const commentsLoading = $derived(isLoadingComments(id));
	const isMine = $derived(
		character !== null && getCurrentUser() === character.author,
	);
	// Deleted characters are only shown to look at, as from a chat with one.
	const editable = $derived(isMine && !(character?.deleted && !isCharacterInMyCharacters(id)));
	const authorFollowed = $derived(
		character !== null && isAuthorFollowed(character.author),
	);

	function toggleFollowAuthor() {
		if (!character) return;
		if (!isAccountRegistered()) {
			openAccountSettings(() => toggleFollowAuthor());
			return;
		}
		if (authorFollowed) unfollowAuthor(character.author);
		else followAuthor(character.author);
	}
	// Already accounted for locally either way — imported-from-another-identity
	// characters land in myCharacters despite not being authored by me, so
	// offering to "save a copy" of them, or auto-saving one on chat start, is
	// redundant (see isCharacterInMyCharacters).
	const alreadyLocal = $derived(
		isMine || (character !== null && isCharacterInMyCharacters(character.id)),
	);
	const pastChats = $derived(
		getChats().filter((c) => c.character_id === id),
	);
	const latestChat = $derived(
		pastChats.reduce<(typeof pastChats)[number] | null>(
			(latest, chat) =>
				chatLastMessageAt(chat) > (latest ? chatLastMessageAt(latest) : -Infinity) ? chat : latest,
			null,
		),
	);
	let publishing = $state(false);

	$effect(() => {
		const authors = character
			? [character.author, ...comments.map((c) => c.author)]
			: comments.map((c) => c.author);
		for (const author of authors) {
			if (author in authorNames) continue;
			authorNames = { ...authorNames, [author]: "" };
			getProfile(author).then(
				(profile) => {
					if (profile) authorNames = { ...authorNames, [author]: profile.username };
				},
				() => {},
			);
		}
	});

	function authorLabel(pubkey: string): string {
		return authorNames[pubkey] || `${pubkey.slice(0, 8)}…`;
	}

	// Messenger-style timestamp: just the time for today, otherwise date + time.
	function formatCommentTime(timestamp: number): string {
		const date = new Date(timestamp);
		const isToday = date.toDateString() === new Date().toDateString();
		const time = date.toLocaleTimeString(undefined, { hour: "2-digit", minute: "2-digit" });
		if (isToday) return time;
		return `${date.toLocaleDateString(undefined, { month: "short", day: "numeric" })}, ${time}`;
	}

	let profileModalPubkey = $state<string | null>(null);

	async function handleStartChat() {
		if (!character) return;
		if (!alreadyLocal) void saveCharacterLocally(character, { auto: true });
		await initPersonas();
		const chat = await createChat(
			character.id,
			character.name,
			getSelectedPersonaId(character.id) ?? null,
		);
		await goto(resolve('/chats/[id]', { id: chat.id }));
	}

	async function handleToggleSaved() {
		if (!character) return;
		if (isCharacterSaved(character.id)) {
			// Unlike a normal unsave (the author's copy is still one search away
			// on the network), this saved copy is the only place this character
			// still exists — losing it here is unrecoverable, so it gets the same
			// destructive-action confirmation as a delete.
			if (character.deleted) {
				const confirmed = await confirmDialog({
					title: m.char_detail_unsave_deleted_confirm_title(),
					message: m.char_detail_unsave_deleted_confirm_message(),
					confirmLabel: m.char_card_unsave(),
					danger: true,
				});
				if (!confirmed) return;
			} else if (!(await getCharacter(character.id).catch(() => null))) {
				// Not deleted, but not reachable on any relay right now either
				// (e.g. saved from an out-of-band source, or the author simply
				// never published it) — same irrecoverable-loss situation as the
				// deleted case above, just without the author's own delete flag.
				const confirmed = await confirmDialog({
					title: m.char_detail_unsave_unreachable_confirm_title(),
					message: m.char_detail_unsave_unreachable_confirm_message(),
					confirmLabel: m.char_card_unsave(),
					danger: true,
				});
				if (!confirmed) return;
			}
			await unsaveCharacter(character.id);
		} else {
			await saveCharacterLocally(character, { auto: false });
		}
	}

	let importInput = $state<HTMLInputElement>();
	let importError = $state("");
	let chatSiteImportPanel: ReturnType<typeof ChatSiteImportPanel> | undefined;

	async function handleImportChat(event: Event) {
		if (!character) return;
		const file = (event.target as HTMLInputElement).files?.[0];
		if (!file) return;
		importError = "";
		try {
			if (!alreadyLocal) void saveCharacterLocally(character, { auto: true });
			await initPersonas();
			const chat = await importChat(
				character.id,
				await file.text(),
				getSelectedPersonaId(character.id) ?? null,
			);
			await goto(resolve('/chats/[id]', { id: chat.id }));
		} catch (err) {
			importError =
				err instanceof Error
					? err.message
					: "Failed to import chat.";
		} finally {
			if (importInput) importInput.value = "";
		}
	}

	/** ChatSiteImportPanel hands back both a character draft (unused here — the
	 *  character already exists) and the recovered conversation, which becomes
	 *  a new chat for this character (see mapProxyChatRequestToHistory). */
	async function handleChatSiteImport(
		_draft: CharacterDraft,
		history: { role: MessageRole; content: string }[],
	) {
		if (!character) return;
		if (!alreadyLocal) await saveCharacterLocally(character, { auto: true });
		await initPersonas();
		const chat = await createChat(
			character.id,
			character.name,
			getSelectedPersonaId(character.id) ?? null,
		);
		for (const message of history) {
			await addMessage(chat.id, message.role, message.content);
		}
		await goto(resolve('/chats/[id]', { id: chat.id }));
	}

	async function handleFork() {
		if (!character) return;
		const fork = await forkCharacter(character);
		notify(m.char_notice_forked({ name: character.name }), { kind: "success", duration: 12_000 });
		await goto(resolve('/characters/[id]/edit', { id: fork.id }));
	}

	async function handlePublish() {
		if (!character) return;
		if (!isAccountRegistered()) {
			openAccountSettings(() => void handlePublish());
			return;
		}
		publishing = true;
		try {
			character = await publishMyCharacter(character.id);
			notify(m.char_notice_published({ name: character.name }), { kind: "success" });
		} catch (error) {
			notifyError(error);
		} finally {
			publishing = false;
		}
	}

	let republishing = $state(false);
	const keepPublished = $derived(character ? isKeepPublished(character.id) : false);

	/** Sends the published character to the current relays again, in case they
	 *  don't have it. Not needed with "keep published". */
	async function handleSendAgain() {
		if (!character) return;
		const confirmed = await confirmDialog({
			title: m.char_detail_send_again_title(),
			message: m.char_detail_republish_confirm_message(),
			confirmLabel: m.char_detail_send_again(),
		});
		if (!confirmed) return;
		republishing = true;
		try {
			character = await publishMyCharacter(character.id);
			notify(m.char_notice_sent({ name: character.name }), { kind: "success" });
		} catch (error) {
			notifyError(error);
		} finally {
			republishing = false;
		}
	}

	let unpublishing = $state(false);

	async function handleUnpublish() {
		if (!character) return;
		const { id, name } = character;
		const confirmed = await confirmDialog({
			title: m.char_detail_unpublish_title(),
			message: m.char_detail_unpublish_message(),
			confirmLabel: m.char_detail_unpublish(),
			danger: true,
		});
		if (!confirmed) return;
		unpublishing = true;
		try {
			await deleteMyCharacter(id);
			character = resolveCharacter(id) ?? character;
			notify(m.char_notice_unpublished({ name }), { kind: "success" });
		} catch (error) {
			notifyError(error);
		} finally {
			unpublishing = false;
		}
	}

	function handleCopyLink() {
		if (character) void copyLink(buildCharacterUrl(character.id, resolve("/characters")), m.char_detail_link_copied());
	}

	/** Whether to publish the character again when relays have lost it. */
	async function handleToggleKeepPublished(event: Event) {
		if (!character) return;
		await setCharacterKeepPublished(character.id, (event.currentTarget as HTMLInputElement).checked);
	}

	let restoring = $state(false);

	/** Undoes unpublishing, see restoreMyCharacter. */
	async function handleRestore() {
		if (!character) return;
		const confirmed = await confirmDialog({
			title: m.char_detail_republish_confirm_title(),
			message: m.char_detail_republish_restore_confirm_message(),
			confirmLabel: m.char_detail_republish(),
		});
		if (!confirmed) return;
		restoring = true;
		try {
			character = await restoreMyCharacter(character.id);
			notify(m.char_notice_published({ name: character.name }), { kind: "success" });
		} catch (error) {
			notifyError(error);
		} finally {
			restoring = false;
		}
	}

	function handleExport() {
		const exported = character;
		if (!exported) return;
		return exportFile(() => exportCharacter(exported), `${safeFilename(exported.name, 'character')}.json`);
	}

	let exportingCard = $state(false);

	/** Exports as a TavernAI/SillyTavern-compatible character-card PNG (see
	 *  state/characters.svelte.ts:exportCharacterAsPng) — for taking this
	 *  character to a third-party site/app that already knows how to read one. */
	async function handleExportCard() {
		const exported = character;
		if (!exported) return;
		exportingCard = true;
		await exportFile(() => exportCharacterAsPng(exported), `${safeFilename(exported.name, 'character')}.png`);
		exportingCard = false;
	}

	async function handleDelete() {
		if (!character) return;
		const { id, name } = character;
		const chats = pastChats;
		const message = localOnly
			? m.char_detail_delete_confirm_message_local()
			: character.deleted
				? m.char_detail_delete_confirm_message_unpublished()
				: m.char_detail_delete_confirm_message_published();
		const request = { title: m.char_detail_delete_confirm_title(), message, confirmLabel: m.char_detail_delete(), danger: true };
		const answer =
			chats.length === 0
				? await confirmDialog(request)
				: await confirmDialogWithExtra({
						...request,
						message: `${message} ${chats.length === 1 ? m.char_detail_delete_chats_stay_one() : m.char_detail_delete_chats_stay({ count: String(chats.length) })}`,
						extraLabel: chats.length === 1 ? m.char_detail_delete_with_chats_one() : m.char_detail_delete_with_chats(),
					});
		if (!answer || answer === "cancel") return;
		try {
			await deleteMyCharacter(id, { removeLocal: true });
			if (answer === "extra") for (const chat of chats) await deleteChat(chat.id);
		} catch (error) {
			notifyError(error);
			return;
		}
		notify(m.char_notice_deleted({ name }), { kind: "success" });
		await goto(resolve('/characters'));
	}

	async function handlePostComment(event: SubmitEvent) {
		event.preventDefault();
		const content = newComment.trim();
		if (!content) return;
		if (!isAccountRegistered()) {
			openAccountSettings(() => void handlePostComment(event));
			return;
		}
		posting = true;
		try {
			await addComment(id, content);
			newComment = "";
		} catch (error) {
			notifyError(error);
		} finally {
			posting = false;
		}
	}

	function handleDeleteComment(comment: Comment) {
		commentDeleteTarget = comment;
	}

	async function confirmDeleteComment() {
		if (!commentDeleteTarget) return;
		const commentId = commentDeleteTarget.id;
		commentDeleteTarget = null;
		await removeComment(id, commentId).catch(notifyError);
	}

	// Replies are flattened one level deep — replying to a reply attaches to
	// its thread's root comment rather than growing an arbitrarily deep tree.
	function threadRootId(comment: Comment): string {
		return comment.parent_id ?? comment.id;
	}

	function startReply(comment: Comment) {
		replyingToCommentId = threadRootId(comment);
		replyingToTargetId = comment.id;
		replyDraft = "";
		replyError = null;
	}

	async function handlePostReply(event: SubmitEvent) {
		event.preventDefault();
		const content = replyDraft.trim();
		if (!content) return;
		if (!isAccountRegistered()) {
			openAccountSettings(() => void handlePostReply(event));
			return;
		}
		posting = true;
		replyError = null;
		try {
			await addComment(id, content, replyingToTargetId);
			replyDraft = "";
			replyingToCommentId = null;
			replyingToTargetId = null;
		} catch (err) {
			replyError = err instanceof Error ? err.message : String(err);
		} finally {
			posting = false;
		}
	}

	async function handleToggleHideComment(comment: Comment) {
		if (isCommentHidden(comment.id)) {
			await unhideComment(comment.id);
		} else {
			await hideComment(comment.id);
		}
	}

	async function handleToggleLike() {
		if (!character) return;
		if (!isAccountRegistered()) {
			openAccountSettings(() => void handleToggleLike());
			return;
		}
		await toggleLike(character.id).catch(notifyError);
	}
</script>

<div class="mx-auto max-w-5xl p-4">
	<a href={resolve('/characters')} class="btn btn-ghost btn-sm mb-4">
		{m.char_detail_back()}
	</a>
	{#if notFound}
		<p class="text-error">{m.char_not_found()}</p>
	{:else if !character}
		<p>{m.char_list_loading()}</p>
	{:else}
		<div class="grid grid-cols-1 gap-6 md:grid-cols-2">
			<div class="flex flex-col gap-4">
				<CharacterImageViewer
					media={character.media ?? []}
					name={character.name}
					contain
					onImageClick={() => (imageExpanded = true)}
					bind:index={imageIndex}
				/>

				{#if imageExpanded}
					<div
						class="fixed inset-0 z-50 flex items-center justify-center bg-black/70 p-6"
						role="button"
						tabindex="0"
						onclick={() => (imageExpanded = false)}
						onkeydown={(e) => e.key === "Escape" && (imageExpanded = false)}
					>
						<div role="presentation" onclick={(e) => e.stopPropagation()}>
							<CharacterImageViewer
								media={character.media ?? []}
								name={character.name}
								class="shadow-2xl"
								fullSize
								onImageClick={() => (imageExpanded = false)}
								keyboardNav
								bind:index={imageIndex}
							/>
						</div>
					</div>
				{/if}

				<div>
					<h1 class="text-2xl font-semibold">
						{character.name}
						<span
							class="badge badge-sm align-middle"
							class:badge-outline={isMine && (localOnly || character.deleted)}
							class:badge-primary={isMine && !localOnly && !character.deleted}
						>
							{#if isMine}
								{localOnly || character.deleted
									? m.char_detail_local_only()
									: m.char_detail_published()}
							{:else}
								{m.char_detail_from_network()}
							{/if}
						</span>
						{#if character.deleted || (!isMine && !reachable)}
							<span class="badge badge-sm badge-warning align-middle">
								{!character.deleted
									? m.char_detail_unreachable_badge()
									: isMine
										? m.char_detail_unpublished_badge()
										: m.char_detail_deleted_badge()}
							</span>
						{/if}
						{#if character.forked_from}
							<span class="badge badge-sm badge-info badge-outline align-middle" title={m.char_card_fork_title()}>
								{m.char_card_fork_badge()}
							</span>
						{/if}
						{#if tokens}
							<span class="badge badge-sm badge-ghost align-middle" title={m.char_form_total_tokens({ count: String(tokens.total) })}>
								{m.char_detail_total_tokens_badge({ count: String(tokens.total) })}
							</span>
						{/if}
					</h1>
					<div
						class="mt-1 flex items-center gap-1.5 text-sm opacity-70"
					>
						<span>{m.char_detail_by()}</span>
						<button
							class="btn btn-xs btn-outline rounded-full"
							type="button"
							onclick={() =>
								(profileModalPubkey =
									character!
										.author)}
						>
							@{authorLabel(
								character.author,
							)}
						</button>
						{#if !isMine}
							<button
								class="btn btn-xs rounded-full"
								class:btn-primary={!authorFollowed}
								class:btn-outline={authorFollowed}
								type="button"
								onclick={toggleFollowAuthor}
							>
								{authorFollowed
									? m.char_detail_unfollow_author()
									: m.char_detail_follow_author()}
							</button>
						{/if}
					</div>
					<div class="mt-1 flex flex-wrap gap-x-2 text-xs opacity-60">
						<span>{m.char_detail_created({ time: formatCommentTime(character.created_at) })}</span>
						{#if character.updated_at !== character.created_at}
							<span>{m.char_detail_updated({ time: formatCommentTime(character.updated_at) })}</span>
						{/if}
					</div>
					{#if reachable}
						<div class="mt-2">
							<button
								class="btn btn-sm rounded-full"
								class:btn-primary={liked}
								class:btn-outline={!liked}
								type="button"
								onclick={handleToggleLike}
							>
								{liked ? m.char_detail_liked() : m.char_detail_like()}
								{#if likeCount !== null}
									<span class="badge badge-sm">{likeCount}</span>
								{/if}
							</button>
						</div>
					{/if}
					{#if character.tags.length || character.language}
						<div
							class="mt-4 flex flex-wrap gap-1"
						>
							{#if character.language}
								<span
									class="badge badge-sm badge-outline"
									>{languageName(
										character.language,
									)}</span
								>
							{/if}
							{#each character.tags as tag (tag)}
								<span
									class="badge badge-sm badge-outline"
									>{tag}</span
								>
							{/each}
						</div>
					{/if}
				</div>

				{#if character.description}
					<div>
						<p
							class="whitespace-pre-wrap text-sm opacity-80"
						>
							{character.description}
						</p>
						{#if tokens}
							<p class="mt-1 text-xs opacity-50">
								{m.char_detail_total_tokens_badge({ count: String(tokens.description) })}
							</p>
						{/if}
					</div>
				{/if}

				<div class="flex flex-col gap-2">
					<PersonaSelectorButton
						characterId={id}
					/>
					{#if latestChat}
						<a
							class="btn btn-soft btn-block"
							href={resolve('/chats/[id]', { id: latestChat.id })}
							>{m.char_detail_continue_latest_chat()}</a
						>
					{/if}
					<button
						class="btn btn-ghost btn-block"
						type="button"
						onclick={handleStartChat}
					>
						{m.char_detail_start_new_chat()}
					</button>
				</div>

				<div class="divider my-0"></div>

				<div class="flex flex-wrap gap-2">
					<div class="dropdown dropdown-top">
						<button tabindex="0" class="btn btn-sm btn-ghost" type="button">
							{m.char_detail_import_chat()}
						</button>
						<ul
							class="menu dropdown-content z-10 w-56 gap-0.5 rounded-box bg-base-200 p-2 shadow-lg"
						>
							<li>
								<button
									type="button"
									onclick={() => importInput?.click()}
								>
									{m.char_detail_import_chat_from_file()}
								</button>
							</li>
							{#if isWailsDesktop()}
								<li>
									<button
										type="button"
										onclick={() => chatSiteImportPanel?.open()}
									>
										{m.char_detail_import_chat_from_site()}
									</button>
								</li>
							{/if}
						</ul>
					</div>
					<input
						bind:this={importInput}
						type="file"
						accept="application/json,.json"
						class="hidden"
						onchange={handleImportChat}
					/>
					<ChatSiteImportPanel bind:this={chatSiteImportPanel} onimport={handleChatSiteImport} />
					<button
						class="btn btn-sm btn-ghost"
						type="button"
						onclick={handleExport}
						>{m.char_detail_export()}</button
					>
					<button
						class="btn btn-sm btn-ghost"
						type="button"
						disabled={exportingCard}
						onclick={handleExportCard}
					>
						{exportingCard ? m.char_detail_exporting_card() : m.char_detail_export_card()}
					</button>
					{#if !localOnly && !character.deleted && reachable}
						<button class="btn btn-sm btn-ghost" type="button" onclick={handleCopyLink}>
							{m.char_detail_copy_link()}
						</button>
					{/if}
					{#if editable}
						<a
							class="btn btn-sm btn-ghost"
							href={resolve('/characters/[id]/edit', { id: character.id })}
							>{m.char_detail_edit()}</a
						>
						<button
							class="btn btn-sm btn-ghost"
							type="button"
							title={m.char_detail_fork_hint()}
							onclick={handleFork}
							>{m.char_detail_fork()}</button
						>
						{#if localOnly}
							<button
								class="btn btn-sm btn-primary"
								type="button"
								disabled={publishing}
								onclick={handlePublish}
							>
								{publishing
									? m.char_detail_publishing()
									: m.char_detail_publish()}
							</button>
						{:else if character.deleted}
							<button
								class="btn btn-sm btn-primary"
								type="button"
								disabled={restoring}
								onclick={handleRestore}
							>
								{restoring
									? m.char_detail_republishing()
									: m.char_detail_republish()}
							</button>
						{:else}
							{#if !keepPublished}
								<button
									class="btn btn-sm btn-ghost"
									type="button"
									disabled={republishing}
									onclick={handleSendAgain}
								>
									{republishing
										? m.char_detail_sending()
										: m.char_detail_send_again()}
								</button>
							{/if}
							<label
								class="label cursor-pointer gap-1.5 py-0"
								title={m.char_detail_keep_published_hint()}
							>
								<input
									type="checkbox"
									class="checkbox checkbox-sm"
									checked={keepPublished}
									onchange={handleToggleKeepPublished}
								/>
								<span class="label-text"
									>{m.char_detail_keep_published_label()}</span
								>
							</label>
						{/if}
						{#if !localOnly && !character.deleted}
							<button
								class="btn btn-sm btn-ghost"
								type="button"
								disabled={unpublishing}
								onclick={handleUnpublish}
							>
								{unpublishing ? m.char_detail_unpublishing() : m.char_detail_unpublish()}
							</button>
						{/if}
						<button
							class="btn btn-sm btn-error btn-outline"
							type="button"
							onclick={handleDelete}
						>
							{m.char_detail_delete()}
						</button>
					{:else}
						<button
							class="btn btn-sm btn-ghost"
							type="button"
							title={m.char_detail_fork_hint()}
							onclick={handleFork}
							>{m.char_detail_fork()}</button
						>
						{#if !alreadyLocal}
							<button
								class="btn btn-sm btn-ghost"
								type="button"
								onclick={handleToggleSaved}
							>
								{isCharacterSaved(character.id)
									? m.char_detail_unsave()
									: m.char_detail_save()}
							</button>
						{/if}
					{/if}
				</div>

				{#if importError}
					<p class="text-sm text-error">
						{importError}
					</p>
				{/if}

				{#if isChatsReady() && pastChats.length}
					<div>
						<h2
							class="mb-1 text-sm font-semibold opacity-70"
						>
							{m.char_detail_continue_past_chat_heading()}
						</h2>
						<ul class="flex flex-col gap-1">
							{#each pastChats as chat (chat.id)}
								<li class="flex items-baseline gap-2">
									<a
										class="link link-hover text-sm"
										href={resolve('/chats/[id]', { id: chat.id })}
									>
										{chat.name}
									</a>
									<span class="text-xs opacity-60">
										{describeMessageCount(chat)}
									</span>
									<span class="text-xs opacity-60">
										{formatCommentTime(chatLastMessageAt(chat))}
									</span>
								</li>
							{/each}
						</ul>
					</div>
				{/if}
			</div>

			<div class="flex flex-col gap-2">
				{#if character.scenario}
					<div
						class="collapse-arrow collapse bg-base-200"
					>
						<input type="checkbox" />
						<div
							class="collapse-title font-medium"
						>
							{m.char_detail_scenario_heading()}{tokens ? m.char_form_tokens_suffix({ count: String(tokens.scenario) }) : ""}
						</div>
						<div
							class="collapse-content whitespace-pre-wrap text-sm opacity-80"
						>
							{character.scenario}
						</div>
					</div>
				{/if}

				{#if character.personality}
					<div
						class="collapse-arrow collapse bg-base-200"
					>
						<input type="checkbox" />
						<div
							class="collapse-title font-medium"
						>
							{m.char_detail_personality_heading()}{tokens ? m.char_form_tokens_suffix({ count: String(tokens.personality) }) : ""}
						</div>
						<div
							class="collapse-content whitespace-pre-wrap text-sm opacity-80"
						>
							{character.personality}
						</div>
					</div>
				{/if}

				{#if character.first_message || character.alternate_greetings.length}
					<div
						class="collapse-arrow collapse bg-base-200"
					>
						<input type="checkbox" />
						<div
							class="collapse-title font-medium"
						>
							{m.char_detail_first_messages_heading()}{tokens ? m.char_form_tokens_suffix({ count: String(tokens.first_message + tokens.alternate_greetings) }) : ""}
						</div>
						<div
							class="collapse-content flex flex-col gap-2 text-sm opacity-80"
						>
							{#if character.first_message}
								<p
									class="whitespace-pre-wrap"
								>
									{character.first_message}
								</p>
							{/if}
							{#each character.alternate_greetings as greeting, i (i)}
								<p
									class="whitespace-pre-wrap border-t border-base-content/10 pt-2"
								>
									{greeting}
								</p>
							{/each}
						</div>
					</div>
				{/if}

				{#if character.example_dialogues.length}
					<div
						class="collapse-arrow collapse bg-base-200"
					>
						<input type="checkbox" />
						<div
							class="collapse-title font-medium"
						>
							{m.char_detail_example_dialogues_heading()}{tokens ? m.char_form_tokens_suffix({ count: String(tokens.example_dialogues) }) : ""}
						</div>
						<div
							class="collapse-content flex flex-col gap-2 text-sm opacity-80"
						>
							{#each character.example_dialogues as dialogue, i (i)}
								<p
									class="whitespace-pre-wrap {i >
									0
										? 'border-t border-base-content/10 pt-2'
										: ''}"
								>
									{dialogue}
								</p>
							{/each}
						</div>
					</div>
				{/if}

				{#if character.system_prompt}
					<div
						class="collapse-arrow collapse bg-base-200"
					>
						<input type="checkbox" />
						<div
							class="collapse-title font-medium"
						>
							{m.char_detail_system_prompt_heading()}{tokens ? m.char_form_tokens_suffix({ count: String(tokens.system_prompt) }) : ""}
						</div>
						<div
							class="collapse-content whitespace-pre-wrap text-sm opacity-80"
						>
							{character.system_prompt}
						</div>
					</div>
				{/if}

				{#if !localOnly}
					<a
						class="btn btn-sm btn-ghost mt-2 w-fit"
						href="{resolve('/characters')}?q={encodeURIComponent(`fork:${character.id}`)}"
					>
						{m.char_detail_view_forks()}
					</a>
				{/if}

				{#if (isMine || !character.deleted) && reachable}
					<div class="mt-4">
						<h2 class="mb-2 text-lg font-semibold">
							{m.char_detail_comments_heading()}
						</h2>

						{#if localOnly}
						<p class="text-sm opacity-60">
							{m.char_detail_local_only_no_comments()}
						</p>
					{:else if character.comments_enabled}
						<form
							class="mb-3 flex flex-col gap-2"
							onsubmit={handlePostComment}
						>
							<textarea
								class="textarea textarea-bordered w-full text-sm"
								placeholder={m.char_detail_comment_placeholder()}
								bind:value={
									newComment
								}
								maxlength={MAX_COMMENT_LENGTH}
								rows="2"
							></textarea>
							<span class="self-end text-xs opacity-50"
								>{newComment.length}/{MAX_COMMENT_LENGTH}</span
							>
							<button
								class="btn btn-sm btn-primary self-end"
								type="submit"
								disabled={posting ||
									!newComment.trim()}
							>
								{posting
									? m.char_detail_posting()
									: m.char_detail_post_comment()}
							</button>
							{#if !isAccountRegistered()}
								<p
									class="text-xs opacity-60"
								>
									{m.char_detail_account_needed_notice()}
								</p>
							{/if}
						</form>

						{#if commentsLoading && comments.length === 0}
							<p
								class="text-sm opacity-60"
							>
								{m.char_detail_loading_comments()}
							</p>
						{:else if comments.length === 0 && getCommentsError(id)}
							<p class="text-sm opacity-70">{m.error_generic({ message: getCommentsError(id) ?? "" })}</p>
						{:else if comments.length === 0}
							<p
								class="text-sm opacity-60"
							>
								{m.char_detail_no_comments()}
							</p>
						{:else}
							{@const visibleComments = comments.filter(
								(c) =>
									!c.parent_id &&
									(isShown(c) || (c.blocked && repliesTo(c).length > 0)),
							)}
							<label class="label cursor-pointer justify-start gap-2 py-0">
								<input
									type="checkbox"
									class="toggle toggle-xs"
									bind:checked={showHiddenComments}
								/>
								<span class="label-text text-xs">{m.char_detail_show_hidden()}</span>
							</label>
							{#if blockedComments > 0}
								<p class="my-1 flex items-center gap-2 text-sm">
									<span class="opacity-60">
										{blockedComments === 1
											? m.char_detail_comments_blocked_one()
											: m.char_detail_comments_blocked({ count: String(blockedComments) })}
									</span>
									<button
										class="btn btn-xs"
										type="button"
										onclick={() => (showBlockedComments = !showBlockedComments)}
									>
										{showBlockedComments ? m.text_hide() : m.text_show()}
									</button>
								</p>
							{/if}
							{#if visibleComments.length === 0}
								{#if comments.some((c) => !c.blocked)}
									<p class="text-sm opacity-60">
										{m.char_detail_all_comments_hidden()}
									</p>
								{/if}
							{:else}
								<ul
									class="flex flex-col gap-3"
								>
									{#each visibleComments as comment (comment.id)}
										{@const hidden = isCommentHidden(comment.id)}
										{@const replies = repliesTo(comment)}
										<li
											class="rounded-box bg-base-200 p-3"
											class:opacity-50={hidden}
										>
											{#if isShown(comment)}
											<div
												class="flex items-center justify-between gap-2"
											>
												<span
													class="text-xs font-semibold opacity-70"
												>
													{authorLabel(
														comment.author,
													)}
													{#if comment.author === character.author}
														<span
															class="badge badge-xs badge-primary ml-1"
															>{m.char_detail_author_badge()}</span
														>
													{/if}
													{#if hidden}
														<span class="badge badge-xs ml-1">{m.char_detail_hidden_badge()}</span>
													{/if}
													<span class="ml-1 font-normal opacity-60" title={formatCommentTime(comment.created_at)}>
														{formatCommentTime(comment.created_at)}
													</span>
												</span>
												<div class="flex gap-1">
													{#if comment.author === getCurrentUser()}
														{#if !comment.deleted}
															<button
																class="btn btn-xs btn-ghost"
																type="button"
																onclick={() =>
																	handleDeleteComment(
																		comment,
																	)}
															>
																{m.char_detail_comment_delete()}
															</button>
														{/if}
													{:else}
														<button
															class="btn btn-xs btn-ghost"
															type="button"
															title={hidden
																? m.char_detail_hide_tooltip_hidden()
																: m.char_detail_hide_tooltip_visible()}
															onclick={() =>
																handleToggleHideComment(
																	comment,
																)}
														>
															{hidden ? m.char_detail_comment_unhide() : m.char_detail_comment_hide()}
														</button>
													{/if}
													{#if comment.author !== getCurrentUser() && !comment.deleted}
														<button
															class="btn btn-xs btn-ghost"
															type="button"
															onclick={() => startReply(comment)}
														>
															{m.char_detail_comment_reply()}
														</button>
													{/if}
												</div>
											</div>
											<p
												class="mt-1 whitespace-pre-wrap text-sm"
												class:line-through={comment.deleted}
											>
												{comment.content}
											</p>
											{#if comment.deleted}
												<p class="mt-1 text-xs italic opacity-70">{m.char_detail_comment_delete_requested()}</p>
											{/if}
											{:else}
											<p class="text-sm italic opacity-60">{m.char_detail_comment_blocked()}</p>
											{/if}

											{#if replies.length > 0}
												<ul class="mt-2 flex flex-col gap-2 border-l-2 border-base-300 pl-3">
													{#each replies as reply (reply.id)}
														{@const replyHidden = isCommentHidden(reply.id)}
														<li class:opacity-50={replyHidden}>
															<div class="flex items-center justify-between gap-2">
																<span class="text-xs font-semibold opacity-70">
																	{authorLabel(reply.author)}
																	{#if reply.author === character.author}
																		<span class="badge badge-xs badge-primary ml-1"
																			>{m.char_detail_author_badge()}</span
																		>
																	{/if}
																	{#if replyHidden}
																		<span class="badge badge-xs ml-1">{m.char_detail_hidden_badge()}</span>
																	{/if}
																	<span class="ml-1 font-normal opacity-60" title={formatCommentTime(reply.created_at)}>
																		{formatCommentTime(reply.created_at)}
																	</span>
																</span>
																<div class="flex gap-1">
																	{#if reply.author === getCurrentUser()}
																		{#if !reply.deleted}
																			<button
																				class="btn btn-xs btn-ghost"
																				type="button"
																				onclick={() => handleDeleteComment(reply)}
																			>
																				{m.char_detail_comment_delete()}
																			</button>
																		{/if}
																	{:else}
																		<button
																			class="btn btn-xs btn-ghost"
																			type="button"
																			title={replyHidden
																				? m.char_detail_hide_tooltip_hidden()
																				: m.char_detail_hide_tooltip_visible()}
																			onclick={() => handleToggleHideComment(reply)}
																		>
																			{replyHidden ? m.char_detail_comment_unhide() : m.char_detail_comment_hide()}
																		</button>
																	{/if}
																	{#if reply.author !== getCurrentUser() && !reply.deleted}
																		<button
																			class="btn btn-xs btn-ghost"
																			type="button"
																			onclick={() => startReply(reply)}
																		>
																			{m.char_detail_comment_reply()}
																		</button>
																	{/if}
																</div>
															</div>
															<p class="mt-1 whitespace-pre-wrap text-sm" class:line-through={reply.deleted}>{reply.content}</p>
															{#if reply.deleted}
																<p class="mt-1 text-xs italic opacity-70">{m.char_detail_comment_delete_requested()}</p>
															{/if}
														</li>
													{/each}
												</ul>
											{/if}

											{#if replyingToCommentId === comment.id}
												<form
													class="mt-2 flex flex-col gap-2 border-l-2 border-base-300 pl-3"
													onsubmit={(event) => handlePostReply(event)}
												>
													<textarea
														class="textarea textarea-bordered w-full text-sm"
														placeholder={m.char_detail_reply_placeholder()}
														bind:value={replyDraft}
														maxlength={MAX_COMMENT_LENGTH}
														rows="2"
													></textarea>
													{#if replyError}
														<p class="text-error text-xs">
															{m.error_generic({ message: replyError })}
														</p>
													{/if}
													<div class="flex gap-1 self-end">
														<button
															class="btn btn-xs"
															type="button"
															onclick={() => {
																replyingToCommentId = null;
																replyingToTargetId = null;
																replyError = null;
															}}
														>
															{m.char_detail_cancel_reply()}
														</button>
														<button
															class="btn btn-xs btn-primary"
															type="submit"
															disabled={posting || !replyDraft.trim()}
														>
															{m.char_detail_post_comment()}
														</button>
													</div>
												</form>
											{/if}
										</li>
									{/each}
								</ul>
							{/if}
						{/if}
					{:else}
						<p class="text-sm opacity-60">
							{m.char_detail_comments_disabled()}
						</p>
					{/if}
					</div>
				{/if}
			</div>
		</div>
	{/if}

	<UserProfileModal
		open={profileModalPubkey !== null}
		pubkey={profileModalPubkey}
		onclose={() => (profileModalPubkey = null)}
	/>

	<ConfirmDialog
		open={commentDeleteTarget !== null}
		title={m.char_detail_comment_delete_title()}
		message={m.char_detail_comment_delete_message()}
		confirmLabel={m.char_detail_comment_delete()}
		danger
		onconfirm={confirmDeleteComment}
		oncancel={() => (commentDeleteTarget = null)}
	/>
</div>
