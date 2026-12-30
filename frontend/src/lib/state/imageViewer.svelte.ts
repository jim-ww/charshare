import { pushState } from '$app/navigation';
import type { ChatSummary, Character } from '$lib/types';

let expandedChat = $state<ChatSummary | undefined>(undefined);
let expandedCharacter = $state<Character | undefined>(undefined);

// Whether we pushed a history entry for the currently-open viewer — lets the
// phone/browser Back button close the overlay instead of navigating away,
// without double-popping history when the user closes it some other way.
let ownsHistoryEntry = false;

if (typeof window !== 'undefined') {
	window.addEventListener('popstate', () => {
		if (!expandedChat) return;
		ownsHistoryEntry = false;
		expandedChat = undefined;
		expandedCharacter = undefined;
	});
}

export function getExpandedImageViewer(): { chat: ChatSummary; character: Character } | undefined {
	if (!expandedChat || !expandedCharacter) return undefined;
	return { chat: expandedChat, character: expandedCharacter };
}

export function openImageViewer(chat: ChatSummary, character: Character): void {
	expandedChat = chat;
	expandedCharacter = character;
	if (typeof window !== 'undefined') {
		pushState('', { imageViewer: true });
		ownsHistoryEntry = true;
	}
}

export function closeImageViewer(): void {
	if (!expandedChat) return;
	expandedChat = undefined;
	expandedCharacter = undefined;
	if (ownsHistoryEntry && typeof window !== 'undefined') {
		ownsHistoryEntry = false;
		history.back();
	}
}
