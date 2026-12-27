import { browser } from '$app/environment';
import { callCore } from '$lib/core';
import type { Keyring, PubKey, User } from '$lib/types';
import { run, runAlongside } from '$lib/storage';
import { notify } from '$lib/state/notifications.svelte';
import { openSettings } from '$lib/state/settingsModal.svelte';
import { m } from '$lib/paraglide/messages.js';

/** The user's identity and profile. The Go core owns them (see
 *  core/data/account.go and core/social/profile.go); this is a copy for the UI
 *  to show. */
interface Account {
	keyring: Keyring;
	/** Whether the user has published a profile, as opposed to a guest, whose
	 *  identity is only used on this device. */
	registered: boolean;
	/** As last seen. */
	profile: User | null;
}

export interface ProfileFields {
	username: string;
	description: string;
	image_url?: string;
}

let account = $state<Account | null>(null);
/** Whether a relay has confirmed the profile. */
let synced = $state(false);
let initPromise: Promise<void> | null = null;
let following: AbortController | null = null;

export const getCurrentUser = (): PubKey | null => account?.keyring.publicKey ?? null;
export const getKeyring = (): Keyring | null => account?.keyring ?? null;
export const getMyProfile = (): User | null => account?.profile ?? null;
export const isAccountReady = (): boolean => account !== null;
export const isAccountRegistered = (): boolean => account?.registered ?? false;
export const isProfileSynced = (): boolean => synced;

/** Throws for guests, who can't publish anything. */
export function requireAccount(): void {
	if (!isAccountRegistered()) throw new Error('Create an account to do this.');
}

/** Creates an identity on first use, without telling anyone about it. */
export function initAuth(): Promise<void> {
	initPromise ??= run<Account>('account.load').then(show);
	return initPromise;
}

function show(next: Account): void {
	account = next;
	synced = false;
	following?.abort();
	following = null;
	if (browser && next.registered) void follow();
}

/** Keeps the profile up to date with changes from other devices. */
async function follow(): Promise<void> {
	const controller = new AbortController();
	following = controller;
	const onEvent = ({ profile, renamedFrom }: { profile: User; renamedFrom?: string }) => {
		if (controller.signal.aborted || !account) return;
		account = { ...account, profile };
		synced = true;
		if (renamedFrom) {
			notify(m.account_renamed({ from: renamedFrom, to: profile.username }), {
				kind: 'warning',
				duration: 0,
				action: { label: m.account_renamed_action(), onClick: () => openSettings('account') }
			});
		}
	};
	try {
		await callCore('account.follow', null, { signal: controller.signal, onEvent });
	} catch (error) {
		if (!controller.signal.aborted) console.warn('Could not follow the own profile:', error);
	}
}

/** Publishes the first profile, making the guest an account. */
export async function registerAccount(fields: ProfileFields): Promise<void> {
	show(await runAlongside<Account>('account.register', fields));
	synced = true;
}

export async function saveProfile(fields: ProfileFields): Promise<void> {
	account = await runAlongside<Account>('account.update', fields);
	synced = true;
}

/** A backup file with the key as a standard `nsec`. */
export const exportAccount = (): Promise<string> => run('account.export');

/** Replaces the identity with one from a backup file or a bare `nsec`. */
export async function importAccount(backup: string): Promise<void> {
	show(await run<Account>('account.import', backup));
}

/** Replaces the identity with a new guest one. The old one is gone unless the
 *  user has a backup. */
export async function logout(): Promise<void> {
	show(await run<Account>('account.logOut'));
}

/** For tests of code that signs by itself. */
export function __setKeyringForTests(keyring: Keyring | null): void {
	account = keyring && { keyring, registered: true, profile: null };
}

export function __setRegisteredForTests(registered: boolean): void {
	if (account) account = { ...account, registered };
}
