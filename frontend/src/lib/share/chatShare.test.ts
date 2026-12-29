import { describe, it, expect, vi, beforeEach, afterEach } from 'vitest';
import { buildCharacterUrl, buildShareUrl, buildSharedChatData } from './chatShare';
import type { Chat, Character } from '$lib/types';

vi.mock('$lib/wails', () => ({ isWailsDesktop: vi.fn(() => false) }));
vi.mock('$lib/core', () => ({ callCore: vi.fn(async () => 'ENCODED') }));
import { isWailsDesktop } from '$lib/wails';

function makeChat(overrides: Partial<Chat> = {}): Chat {
	return {
		id: 'chat-1',
		character_id: 'char-1',
		persona_id: null,
		name: 'Test chat',
		messages: [
			{ id: 'm1', parent_id: null, role: 'character', content: 'Hi there!', created_at: 1, updated_at: 1 },
			{ id: 'm2', parent_id: 'm1', role: 'user', content: 'Hello 👋 with unicode ünïcödé', created_at: 2, updated_at: 2 }
		],
		root_id: 'm1',
		active_child: { m1: 'm2' },
		created_at: 0,
		draft: '',
		editing_message_id: null,
		editing_draft: '',
		image_index: 0,
		backgrounds: [],
		active_background: null,
		tts_provider: { provider: 'local' },
		tts_voice_id: 'f1',
		tts_pitch: 1,
		tts_speed: 1,
		...overrides
	};
}

function makeCharacter(overrides: Partial<Character> = {}): Character {
	return {
		id: 'char-1',
		version: 1,
		name: 'Aria',
		media: [{ url: 'https://example.com/a.png', type: 'image' }],
		description: '',
		personality: '',
		scenario: '',
		tags: [],
		nsfw: false,
		language: 'en',
		system_prompt: '',
		first_message: '',
		alternate_greetings: [],
		example_dialogues: [],
		comments_enabled: true,
		forked_from: null,
		author: 'pub-1',
		created_at: 0,
		updated_at: 0,
		deleted: false,
		deleted_at: null,
		...overrides
	} as Character;
}

describe('buildSharedChatData', () => {
	it('only includes the active path, not other branches', () => {
		const chat = makeChat({
			messages: [
				{ id: 'm1', parent_id: null, role: 'character', content: 'root', created_at: 1, updated_at: 1 },
				{ id: 'm2', parent_id: 'm1', role: 'user', content: 'active branch', created_at: 2, updated_at: 2 },
				{ id: 'm3', parent_id: 'm1', role: 'user', content: 'inactive branch', created_at: 3, updated_at: 3 }
			],
			root_id: 'm1',
			active_child: { m1: 'm2' }
		});
		const data = buildSharedChatData(chat, makeCharacter(), null);
		expect(data.messages.map((m) => m.content)).toEqual(['root', 'active branch']);
	});
});

describe('buildShareUrl', () => {
	beforeEach(() => {
		vi.stubGlobal('location', { origin: 'https://self-hosted.example' });
	});
	afterEach(() => {
		vi.unstubAllGlobals();
		vi.mocked(isWailsDesktop).mockReturnValue(false);
	});

	it('uses the current origin outside Wails, so self-hosted deployments link to themselves', async () => {
		const data = buildSharedChatData(makeChat(), makeCharacter(), 'Jim');
		const url = await buildShareUrl(data, '/shared');
		expect(url.startsWith('https://self-hosted.example/shared?d=ENCODED')).toBe(true);
	});

	it("uses the public web app's origin inside Wails, whose own origin isn't a normal http(s) URL", async () => {
		vi.mocked(isWailsDesktop).mockReturnValue(true);
		const data = buildSharedChatData(makeChat(), makeCharacter(), 'Jim');
		const url = await buildShareUrl(data, '/shared');
		expect(url.startsWith('https://jim-ww.github.io/charshare/shared?d=ENCODED')).toBe(true);
		expect(url).not.toContain('self-hosted.example');
	});
});

describe('buildCharacterUrl', () => {
	afterEach(() => {
		vi.unstubAllGlobals();
		vi.mocked(isWailsDesktop).mockReturnValue(false);
	});

	it('leads to the page here, or to the public web app from the desktop app', () => {
		vi.stubGlobal('location', { origin: 'https://example.com' });
		expect(buildCharacterUrl('pk:0b0e7a4e', '/app/characters')).toBe('https://example.com/app/characters/pk:0b0e7a4e');
		vi.mocked(isWailsDesktop).mockReturnValue(true);
		expect(buildCharacterUrl('pk:a b/c', '/characters')).toBe('https://jim-ww.github.io/charshare/characters/pk:a%20b%2Fc');
	});
});
