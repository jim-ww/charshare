import assert from 'node:assert/strict';
import { spawn } from 'node:child_process';
import { once } from 'node:events';
import { after, before, it } from 'node:test';
import { nsecEncode } from 'nostr-tools/nip19';
import { finalizeEvent, getPublicKey } from 'nostr-tools/pure';
import { CHARACTER, inEachBrowser, origin, seedPage } from './setup.mjs';

const key = (n) => new Uint8Array(32).fill(n);
const [me, author, friend] = [1, 2, 3].map((n) => getPublicKey(key(n)));

let relay;
let url;
before(async () => {
	relay = spawn('go', ['run', './frontend/e2e/relay'], { cwd: new URL('../..', import.meta.url), detached: true, stdio: ['ignore', 'pipe', 'inherit'] });
	const [address] = await once(relay.stdout, 'data');
	url = String(address).trim();
});
after(() => process.kill(-relay.pid));

/** Sends one message and returns the replies up to the last one. */
async function ask(message, last) {
	const socket = new WebSocket(url);
	const replies = [];
	await new Promise((resolve, reject) => {
		socket.onerror = reject;
		socket.onopen = () => socket.send(JSON.stringify(message));
		socket.onmessage = ({ data }) => {
			replies.push(JSON.parse(data));
			if (replies.at(-1)[0] === last) resolve();
		};
	});
	socket.close();
	return replies;
}
const publish = (secret, template) => ask(['EVENT', finalizeEvent({ content: '', tags: [], created_at: Math.floor(Date.now() / 1000), ...template }, secret)], 'OK');
const find = async (filter) => (await ask(['REQ', 'x', filter], 'EOSE')).filter(([type]) => type === 'EVENT').map(([, , event]) => event);

/** Waits until the relay has a matching event that also passes the check. */
async function published(filter, check = () => true) {
	for (let i = 0; i < 100; i++) {
		const event = (await find(filter)).find(check);
		if (event) return event;
		await new Promise((resolve) => setTimeout(resolve, 100));
	}
	assert.fail(`never published: ${JSON.stringify(filter)}`);
}

// Each browser needs its own accounts, as they share the relay.
let nextKey = 10;

inEachBrowser((t) => {
	it('registers, edits the profile and publishes a relay list', async () => {
		await seedPage(t.page, { 'charshare:preferences': { nostrRelays: [url] } });
		await t.page.goto(`${origin}/characters`);
		const settings = async (tab) => {
			await t.page.getByRole('button', { name: 'Settings' }).first().click();
			await t.page.getByRole('button', { name: tab, exact: true }).click();
		};
		await settings('Account');
		await t.page.getByRole('button', { name: 'Create account' }).click();
		const name = `jo${nextKey++}`;
		await t.page.getByLabel('Username').fill(name);
		await t.page.getByRole('button', { name: 'Create account' }).click();
		await t.page.getByText('Synced', { exact: true }).waitFor();
		const claim = await published({ kinds: [31334], '#d': [name] });
		const own = { kinds: [0], authors: [claim.pubkey] };
		assert.equal(JSON.parse((await published(own)).content).name, name);

		await t.page.getByRole('button', { name: 'Edit', exact: true }).click();
		await t.page.getByLabel('Description').fill('hello');
		await t.page.getByRole('button', { name: 'Save profile' }).click();
		const edited = await published(own, (event) => JSON.parse(event.content).about === 'hello');
		assert.equal(JSON.parse(edited.content).name, name);
		await t.page.getByText('hello', { exact: true }).waitFor();

		await t.page.reload();
		await settings('Network');
		await t.page.locator('textarea').nth(1).fill('wss://one.example');
		await t.page.getByRole('button', { name: 'Save', exact: true }).nth(1).click();
		const list = await published({ kinds: [10002], authors: [claim.pubkey] });
		assert.deepEqual(list.tags, [['r', 'wss://one.example']]);
	});

	it('signs in with a key', async () => {
		const secret = key(nextKey++);
		const pubkey = getPublicKey(secret);
		const now = Math.floor(Date.now() / 1000);
		await publish(secret, { kind: 0, content: '{"name":"first","lud16":"x"}', created_at: now - 100 });
		await seedPage(t.page, { 'charshare:preferences': { nostrRelays: [url] } });
		await t.page.goto(`${origin}/characters`);
		await t.page.getByRole('button', { name: 'Settings' }).first().click();
		await t.page.getByRole('button', { name: 'Account', exact: true }).click();
		await t.page.getByRole('button', { name: 'Log in' }).click();
		await t.page.locator('input[type=password]').fill(nsecEncode(secret));
		await t.page.getByRole('button', { name: 'Log in' }).click();
		await t.page.getByRole('dialog').getByText('first', { exact: true }).waitFor();
		assert.equal((await find({ authors: [pubkey] })).length, 1, 'signing in published something');

		// Changed on another device.
		await publish(secret, { kind: 0, content: '{"name":"second"}', created_at: now - 50 });
		await t.page.getByRole('dialog').getByText('second', { exact: true }).waitFor();
	});

	it('follows an author without losing contacts from other apps', async () => {
		await publish(key(1), { kind: 3, content: 'other app', tags: [['p', friend, 'wss://friend.example', 'pal']], created_at: Math.floor(Date.now() / 1000) + 5 });
		const id = `${author}:one`;
		await seedPage(t.page, {
			'charshare:keyring': { publicKey: me, secretKey: Buffer.from(key(1)).toString('hex') },
			'charshare:account-registered': true,
			'charshare:preferences': { nostrRelays: [url] },
			'charshare:saved-characters': { [id]: { auto: false, character: { ...CHARACTER, id, author } } }
		});
		await t.page.goto(`${origin}/characters/${id}`);
		await t.page.getByRole('button', { name: 'Follow', exact: true }).click({ timeout: 20_000 });
		await t.page.getByRole('button', { name: 'Following', exact: true }).waitFor();
		let list;
		for (let i = 0; i < 50 && list?.tags.length !== 2; i++) {
			await t.page.waitForTimeout(100);
			[list] = await find({ kinds: [3], authors: [me] });
		}
		assert.deepEqual(list.tags, [['p', friend, 'wss://friend.example', 'pal'], ['p', author]]);
		assert.equal(list.content, 'other app');
		await t.page.reload();
		await t.page.getByRole('button', { name: 'Following', exact: true }).click({ timeout: 20_000 });
		await t.page.getByRole('button', { name: 'Follow', exact: true }).waitFor();
		// WebKit reports sockets that a reload closes.
		assert.deepEqual(t.errors.filter((error) => !error.includes('access control checks')), []);
	});
});
