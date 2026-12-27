import { describe, it, expect } from 'vitest';
import { exportAccount, getCurrentUser, getKeyring, getMyProfile, importAccount, initAuth, isAccountReady, isAccountRegistered, logout } from './auth.svelte';

describe('account', () => {
	it('starts as a guest, and can be replaced and logged out of', async () => {
		expect(isAccountReady()).toBe(false);
		await initAuth();
		const guest = getCurrentUser();
		expect(guest).toMatch(/^[0-9a-f]{64}$/);
		expect(isAccountRegistered()).toBe(false);

		await importAccount('{"version":2,"nsec":"nsec1vl029mgpspedva04g90vltkh6fvh240zqtv9k0t9af8935ke9laqsnlfe5","username":"jo","description":"hi"}');
		expect(getCurrentUser()).toBe('7e7e9c42a91bfef19fa929e5fda1b72e0ebc1a4c1141673e2794234d86addf4e');
		expect(isAccountRegistered()).toBe(true);
		expect(getMyProfile()?.username).toBe('jo');
		expect(JSON.parse(await exportAccount())).toMatchObject({ username: 'jo', description: 'hi' });

		await expect(importAccount('nsec1x')).rejects.toThrow('Unrecognized');
		expect(getMyProfile()?.username).toBe('jo');

		const { secretKey } = getKeyring()!;
		await logout();
		expect(isAccountRegistered()).toBe(false);
		expect(getMyProfile()).toBeNull();
		expect(getKeyring()!.secretKey).not.toBe(secretKey);
	});
});
