import assert from 'node:assert/strict';
import { spawn } from 'node:child_process';
import { once } from 'node:events';
import { after, before, it } from 'node:test';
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

inEachBrowser((t) => {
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
