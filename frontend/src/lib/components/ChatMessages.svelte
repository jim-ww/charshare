<script lang="ts">
	import { untrack } from "svelte";
	import type { Chat, Character, Message, MessageId } from "$lib/types";
	import { getActivePath, messageText } from "$lib/state/chats.svelte";
	import { getEditingMessageId } from "$lib/state/chatEditing.svelte";
	import { getPreferences } from "$lib/state/preferences.svelte";
	import { renderInSteps } from "$lib/renderInSteps.svelte";
	import ChatBubble from "./ChatBubble.svelte";

	interface Props {
		chat: Chat;
		character: Character | undefined;
	}

	let { chat, character }: Props = $props();

	const messages = $derived(getActivePath(chat));
	const blocks = $derived(toBlocks(messages));
	// The newest ones first, as the chat opens at its end.
	const rendered = renderInSteps(() => blocks.length, 3, 1);
	const shown = $derived(blocks.slice(-rendered.count));
	const chatOpacity = $derived(getPreferences().chatOpacity / 100);

	let scrollContainer: HTMLDivElement;

	const BLOCK_SIZE = 10;
	const blockOf = new Map<MessageId, number>();

	/** Splits the conversation into blocks, as adding an element makes the
	 *  browser check the style of all its siblings. A message stays in its block
	 *  when others are added or deleted, so that it isn't rendered again. */
	function toBlocks(messages: Message[]): { id: number; messages: Message[] }[] {
		const blocks: { id: number; messages: Message[] }[] = [];
		for (const message of messages) {
			const last = blocks.at(-1);
			const next = last ? last.id + (last.messages.length < BLOCK_SIZE ? 0 : 1) : 0;
			const id = blockOf.get(message.id) ?? next;
			blockOf.set(message.id, id);
			if (last?.id === id) last.messages.push(message);
			else blocks.push({ id, messages: [message] });
		}
		return blocks;
	}

	// Re-run whenever a message is added and scroll it into view — but not
	// while a message is being edited, since saving an edit elsewhere in the
	// thread updates `messages` too, and jumping to the bottom would
	// yank the view away from whatever message the user is actively editing.
	$effect(() => {
		const lastMessage = messages.at(-1);
		if (!lastMessage || getEditingMessageId() !== null) return;
		messageText(lastMessage);
		untrack(() => {
			scrollContainer.scrollTo({
				top: scrollContainer.scrollHeight,
				behavior: "smooth",
			});
		});
	});
</script>

<!-- Reversed, so that the position counts from the end, and older messages added
     above don't move what is on screen. The margin keeps short chats at the top. -->
<div class="flex h-full flex-col-reverse overflow-y-auto p-4" bind:this={scrollContainer}>
	<div class="mb-auto shrink-0">
		{#each shown as block (block.id)}
			<!-- Wider than its content, as content-visibility cuts off shadows. -->
			<div class="-mx-2 px-2 [content-visibility:auto] [contain-intrinsic-size:auto_90rem]">
				{#each block.messages as message (message.id)}
					{#if character}
						<div style="opacity: {chatOpacity}">
							<ChatBubble {chat} {message} {character} />
						</div>
					{/if}
				{/each}
			</div>
		{/each}
	</div>
</div>
