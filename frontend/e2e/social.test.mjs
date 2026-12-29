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
		await t.page.getByText('Your public profile is up to date').waitFor();
		const claim = await published({ kinds: [31334], '#d': [name] });
		const own = { kinds: [0], authors: [claim.pubkey] };
		assert.equal(JSON.parse((await published(own)).content).name, name);

		// The reminder goes away once there is a backup.
		const reminder = t.page.getByText('Account created! Save a backup');
		await reminder.waitFor();
		const download = t.page.waitForEvent('download');
		await t.page.getByRole('dialog').getByRole('button', { name: 'Download backup' }).click();
		await download;
		await reminder.waitFor({ state: 'detached' });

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

	/** Publishes a character, and returns its ID and event. */
	async function character(secret, name, { published_at = now() - 100, tags = [], ...content } = {}) {
		const id = `${name.toLowerCase().replaceAll(' ', '-')}-${t.engine}`;
		const words = name.toLowerCase().split(' ').map((word) => ['n', word]);
		const event = finalizeEvent({
			kind: 31333, created_at: published_at, content: JSON.stringify({ ...CHARACTER, name, ...content }),
			tags: [['d', id], ['published_at', String(published_at)], ...words, ...tags.map((tag) => ['t', tag])]
		}, secret);
		assert.equal((await ask(['EVENT', event], 'OK'))[0][2], true);
		return { id: `${event.pubkey}:${id}`, address: `31333:${event.pubkey}:${id}`, event };
	}
	const now = () => Math.floor(Date.now() / 1000);
	const signedIn = (secret) => ({
		'charshare:keyring': { publicKey: getPublicKey(secret), secretKey: Buffer.from(secret).toString('hex') },
		'charshare:account-registered': true,
		'charshare:preferences': { nostrRelays: [url] }
	});
	/** Presses "Copy link" and returns what it copies. */
	async function copiedLink() {
		await t.page.evaluate(() => {
			Object.defineProperty(navigator, 'clipboard', { configurable: true, value: { writeText: async (text) => (window.copied = text) } });
		});
		await t.page.getByRole('button', { name: 'Copy link' }).click();
		await t.page.getByText('Link copied.').waitFor();
		return t.page.evaluate(() => window.copied);
	}
	const noErrors = () => assert.deepEqual(t.errors.filter((error) => !error.includes('access control checks')), []);

	it('creates, edits, deletes and restores an own character', async () => {
		const secret = key(nextKey++);
		await seedPage(t.page, signedIn(secret));
		await t.page.goto(`${origin}/characters/new`);
		await t.page.getByLabel('Name', { exact: true }).fill('Zed One');
		await t.page.getByLabel(/Keep local-only/).uncheck();
		await t.page.getByRole('button', { name: 'Create character' }).click();
		const own = { kinds: [31333], authors: [getPublicKey(secret)] };
		const first = await published(own);
		assert.equal(JSON.parse(first.content).name, 'Zed One');

		await t.page.getByRole('link', { name: /Zed One/ }).first().click();
		await t.page.getByRole('link', { name: 'Edit', exact: true }).click();
		await t.page.getByLabel('Name', { exact: true }).fill('Zed Two');
		await t.page.getByRole('button', { name: 'Save changes' }).click();
		const second = await published(own, (event) => event.id !== first.id);
		assert.equal(JSON.parse(second.content).name, 'Zed Two');
		const tag = (event, name) => event.tags.find(([key]) => key === name)[1];
		assert.equal(tag(second, 'd'), tag(first, 'd'));
		assert.equal(tag(second, 'published_at'), tag(first, 'published_at'));

		await t.page.goto(`${origin}/characters/${getPublicKey(secret)}:${tag(first, 'd')}`);
		await t.page.getByRole('heading', { name: 'Zed Two' }).waitFor();
		const link = await copiedLink();
		assert.equal(link, `${origin}/characters/${getPublicKey(secret)}:${tag(first, 'd')}`);
		const press = (name) => t.page.getByRole('button', { name, exact: true }).first().click();
		const confirm = (name) => t.page.getByRole('dialog').getByRole('button', { name, exact: true }).first().click();
		await press('Unpublish');
		await confirm('Unpublish');
		await published(own, (event) => JSON.parse(event.content).deleted);
		await published({ kinds: [5], authors: own.authors });
		await t.page.getByText('Not published anymore').waitFor();

		await t.page.goto(link);
		await press('Publish again');
		await confirm('Publish again');
		const restored = await published(own, (event) => !JSON.parse(event.content).deleted);
		assert.equal(JSON.parse(restored.content).name, 'Zed Two');

		// Saving an unpublished character would publish it again.
		await press('Unpublish');
		await confirm('Unpublish');
		await t.page.getByText('Not published anymore').waitFor();
		const unpublished = await published(own, (event) => JSON.parse(event.content).deleted);
		await t.page.getByRole('link', { name: 'Edit', exact: true }).click();
		await t.page.getByLabel('Name', { exact: true }).fill('Zed Three');
		await press('Save changes');
		await confirm('Cancel');
		await t.page.waitForTimeout(500);
		assert.equal((await find(own))[0].id, unpublished.id);
		await press('Save changes');
		await confirm('Save and publish');
		await published(own, (event) => JSON.parse(event.content).name === 'Zed Three' && !JSON.parse(event.content).deleted);

		await t.page.goto(link);
		await press('Unpublish');
		await confirm('Unpublish');
		await t.page.getByText('Not published anymore').waitFor();
		// Nothing is left to delete there, so only this device's copy goes.
		const everything = { authors: own.authors };
		await published({ kinds: [5], ...everything }, (event) => event.created_at >= unpublished.created_at);
		await t.page.waitForTimeout(1000);
		const before = (await find(everything)).map((event) => event.id).sort();
		await press('Start new chat');
		await t.page.waitForURL(/\/chats\//);
		await t.page.goto(link);
		await press('Delete');
		await t.page.getByText(/Your chat with it stays/).waitFor();
		await confirm('Delete with its chat');
		await t.page.getByText('Deleted Zed Three.').waitFor();
		await t.page.waitForTimeout(1000);
		assert.deepEqual((await find(everything)).map((event) => event.id).sort(), before);
		assert.equal(await t.page.getByRole('link', { name: /Zed Three/ }).count(), 0);
		await t.page.goto(link);
		await t.page.getByRole('heading', { name: 'Zed Three' }).waitFor();
		await t.page.getByRole('button', { name: 'Fork', exact: true }).waitFor();
		assert.equal(await t.page.getByRole('link', { name: 'Edit', exact: true }).count(), 0);
		await t.page.goto(`${origin}/chats`);
		await t.page.getByText(/^Select a conversation/).waitFor();
		assert.equal(await t.page.getByText('Zed Three').count(), 0);
		noErrors();
	});

	it('opens links to characters with unusual IDs', async () => {
		const secret = key(nextKey++);
		const name = 'a name/with?odd#parts 100%';
		const published_at = now() - 100;
		await publish(secret, {
			kind: 31333, created_at: published_at, content: JSON.stringify({ ...CHARACTER, name: 'Oddly Linked' }),
			tags: [['d', name], ['published_at', String(published_at)], ['n', 'oddly']]
		});
		await seedPage(t.page, { 'charshare:preferences': { nostrRelays: [url] } });
		// As written by CharacterLink in core/share.
		const link = `${origin}/characters/${getPublicKey(secret)}:a%20name%2Fwith%3Fodd%23parts%20100%25`;
		await t.page.goto(link);
		await t.page.getByRole('heading', { name: 'Oddly Linked' }).waitFor();
		assert.equal(await copiedLink(), link);
		await t.page.reload();
		await t.page.getByRole('heading', { name: 'Oddly Linked' }).waitFor();

		await t.page.goto(`${origin}/characters`);
		const search = t.page.getByPlaceholder(/^Search by name/).first();
		await search.fill(link.replace(origin, 'https://example.com'));
		await search.press('Enter');
		await t.page.getByRole('heading', { name: 'Oddly Linked' }).waitFor();
		assert.equal(await search.inputValue(), '');
		noErrors();
	});

	it('browses and searches', async () => {
		const secret = key(nextKey++);
		const word = `w${t.engine}`;
		for (let i = 0; i < 65; i++) await character(secret, `${word} N${i}`, { published_at: now() + 1000 - i, tags: i % 2 ? [] : ['even'] });
		await seedPage(t.page, { 'charshare:preferences': { nostrRelays: [url] } });
		await t.page.goto(`${origin}/characters`);
		const cards = t.page.getByRole('link', { name: new RegExp(`${word} N\\d+`) });
		await t.page.getByRole('link', { name: new RegExp(`${word} N0\\b`) }).first().waitFor();
		await t.page.getByRole('button', { name: 'Load more' }).click();
		await t.page.getByRole('link', { name: new RegExp(`${word} N40\\b`) }).first().waitFor();

		const search = t.page.getByPlaceholder(/^Search by name/).first();
		await search.fill(`${word} n64`);
		await search.press('Enter');
		await t.page.getByRole('link', { name: new RegExp(`${word} N64\\b`) }).first().waitFor();
		await t.page.waitForFunction((word) => !document.body.innerText.includes(`${word} N0`), word);
		assert.ok((await cards.count()) > 0);
		await search.fill(`@${getPublicKey(secret)}`);
		await search.press('Enter');
		await t.page.getByRole('link', { name: new RegExp(`${word} N7\\b`) }).first().waitFor();

		// Leaving out a tag, first in the text and then with the picker.
		const listed = (n) => t.page.getByRole('link', { name: new RegExp(`${word} N${n}\\b`) }).first();
		await search.fill('-even');
		await search.press('Enter');
		await listed(1).waitFor();
		assert.equal(await listed(0).count(), 0);
		await search.fill('');
		await search.press('Enter');
		await listed(0).waitFor();
		await t.page.getByPlaceholder('Custom tag…').fill('even');
		await t.page.getByRole('button', { name: 'Add', exact: true }).click();
		await listed(1).waitFor({ state: 'detached' });
		await listed(0).waitFor();
		await t.page.getByRole('checkbox', { name: 'even', exact: true }).click();
		await listed(0).waitFor({ state: 'detached' });
		await listed(1).waitFor();
		assert.match(t.page.url(), /tags=-even/);
		await t.page.reload();
		await listed(1).waitFor();
		assert.equal(await listed(0).count(), 0);
		await t.page.getByRole('checkbox', { name: 'not even' }).click();
		await listed(0).waitFor();
		assert.equal(await t.page.getByRole('checkbox', { name: /even/ }).count(), 0);
		noErrors();
	});

	it('leads to the characters of an author, blocks and unblocks them', async () => {
		const secret = key(nextKey++);
		const { id } = await character(secret, 'Blockable One');
		await character(secret, 'Blockable Two');
		const username = `blockable${nextKey}`;
		await publish(secret, { kind: 0, content: JSON.stringify({ name: username }), created_at: now() - 100 });
		await publish(secret, { kind: 31334, content: '{"claimed_at":1,"deleted":false}', created_at: now() - 100, tags: [['d', username]] });
		await seedPage(t.page, { 'charshare:preferences': { nostrRelays: [url] } });
		await t.page.goto(`${origin}/characters/${id}`);
		const card = (name) => t.page.getByRole('link', { name: new RegExp(name) });
		const press = (name) => t.page.getByRole('button', { name, exact: true }).click();
		await t.page.getByRole('button', { name: /^@/ }).click();
		await press('Their characters');
		await card('Blockable Two').first().waitFor();
		await card('Blockable One').first().getByTitle('Block author').click();
		await card('Blockable').first().waitFor({ state: 'detached' });
		await press('Undo');
		await card('Blockable Two').first().getByTitle('Hide character').click();
		const notice = await t.page.getByText(/^Blockable Two is hidden from the list/).boundingBox();
		const navigation = await t.page.locator('nav').first().boundingBox();
		assert.ok(notice.y > navigation.y + navigation.height, 'the notice covers the navigation');
		await card('Blockable Two').first().waitFor({ state: 'detached' });
		await press('Undo');
		await card('Blockable Two').first().getByTitle('Block author').click();
		await card('Blockable').first().waitFor({ state: 'detached' });

		await t.page.reload();
		await t.page.getByText('You have blocked this author').waitFor();
		await press('See what you have blocked');
		await press('Unblock');
		await t.page.getByText("You haven't blocked anyone.").waitFor();

		// By name or key, listed by name.
		const settings = t.page.locator('dialog[open]');
		const block = async (author) => {
			await settings.getByPlaceholder('@name or public key').fill(author);
			await settings.getByRole('button', { name: 'Block', exact: true }).click();
		};
		await block('@nobody at all');
		await settings.getByText('Nobody called nobody at all was found.').waitFor();
		await block(`@${username}`);
		await settings.getByText(`@${username}`).waitFor();
		await t.page.goto(`${origin}/characters?q=@${username}`);
		await t.page.getByText('You have blocked this author').waitFor();
		await press('See what you have blocked');
		await settings.getByText(`@${username}`).waitFor();
		await press('Unblock');
		await block(getPublicKey(secret));
		await settings.getByText(`@${username}`).waitFor();
		await press('Unblock');
		await t.page.getByText("You haven't blocked anyone.").waitFor();
		await t.page.goto(`${origin}/characters?q=@${getPublicKey(secret)}`);
		await card('Blockable Two').first().waitFor();

		await t.page.goto(`${origin}/characters`);
		await t.page.getByTitle('Block author').first().waitFor();
		await t.page.getByPlaceholder(/^Search by name/).first().fill('@nobody');
		await t.page.getByText('Press Enter to search the network for "@nobody".').waitFor();
		assert.equal(await t.page.getByText('No characters found.').count(), 0);
		noErrors();
	});

	it('goes on with what needs an account after creating one', async () => {
		const writer = key(nextKey++);
		const { id } = await character(writer, 'Worth an account');
		await publish(writer, { kind: 0, content: JSON.stringify({ name: 'writer' }), created_at: now() - 100 });
		await seedPage(t.page, { 'charshare:preferences': { nostrRelays: [url] } });
		await t.page.goto(`${origin}/characters/${id}`);
		const settings = t.page.locator('dialog[open]');
		await t.page.getByRole('button', { name: /^@/ }).click();
		await settings.getByRole('button', { name: 'Follow', exact: true }).click();
		await settings.getByRole('button', { name: 'Create account' }).waitFor();
		await t.page.keyboard.press('Escape');
		await settings.waitFor({ state: 'detached' });

		await t.page.getByRole('button', { name: /^Like/ }).click();
		await settings.getByRole('button', { name: 'Create account' }).click();
		await settings.getByLabel('Username').fill(`liker${nextKey}`);
		await settings.getByRole('button', { name: 'Create account' }).click();
		await t.page.getByRole('button', { name: /^Liked\s*1$/ }).waitFor();
		await settings.waitFor({ state: 'detached' });
		assert.match(t.page.url(), /\/characters\/[^/]+$/);
		noErrors();
	});

	it('opens dialogs with the focus on their content', async () => {
		const writer = key(nextKey++);
		const { id } = await character(writer, 'Focusable');
		await seedPage(t.page, { 'charshare:preferences': { nostrRelays: [url] } });
		const focused = (text) =>
			t.page.waitForFunction((start) => {
				const element = document.activeElement;
				return element.closest('dialog[open] .modal-box') && element.innerText.trim().startsWith(start);
			}, text);
		const close = async () => {
			await t.page.keyboard.press('Escape');
			await t.page.locator('dialog[open]').waitFor({ state: 'detached' });
		};
		for (const width of [1280, 390]) {
			await t.page.setViewportSize({ width, height: 800 });
			await t.page.goto(`${origin}/characters/${id}`);
			await t.page.getByRole('button', { name: /^Like/ }).click();
			if (width > 640) await focused('Account');
			else await t.page.waitForFunction(() => document.activeElement.matches('dialog[open] [tabindex="-1"]'));
			await close();
			await t.page.getByRole('button', { name: /^@|^Anonymous|^Unnamed/ }).first().click();
			await t.page.waitForFunction(() => document.activeElement.matches('dialog[open] .modal-box'));
			await close();
		}
		await t.page.locator('nav [tabindex="0"], nav summary, nav label').first().click();
		await t.page.locator('nav').getByRole('button', { name: 'Settings' }).locator('visible=true').click();
		await focused('Account');
		noErrors();
	});

	it('comments and likes', async () => {
		const [writer, reader, other] = [key(nextKey++), key(nextKey++), key(nextKey++)];
		const { id, address } = await character(writer, 'Talkative', { comments_enabled: true });
		const theirs = finalizeEvent({
			kind: 1111, created_at: now() - 50, content: 'their comment',
			tags: [['A', address], ['K', '31333'], ['P', getPublicKey(writer)], ['a', address], ['k', '31333'], ['p', getPublicKey(writer)]]
		}, other);
		await ask(['EVENT', theirs], 'OK');
		await seedPage(t.page, signedIn(reader));
		await t.page.goto(`${origin}/characters/${id}`);
		await t.page.getByText('their comment').waitFor();
		const mine = (kind) => ({ kinds: [kind], authors: [getPublicKey(reader)] });

		await t.page.getByRole('button', { name: 'Reply', exact: true }).click();
		await t.page.getByPlaceholder(/reply/i).fill('my reply');
		await t.page.getByRole('button', { name: 'Post comment' }).last().click();
		const reply = await published(mine(1111));
		assert.deepEqual(reply.tags.find(([name]) => name === 'e').slice(0, 2), ['e', theirs.id]);
		assert.deepEqual(reply.tags.find(([name]) => name === 'A').slice(0, 2), ['A', address]);
		await t.page.getByText('my reply').waitFor();

		// Blocking someone hides what they wrote, but not the replies to it.
		await t.page.getByRole('button', { name: 'Settings', exact: true }).click();
		const settings = t.page.locator('dialog[open]');
		await settings.getByText('Content', { exact: true }).first().click();
		await settings.getByPlaceholder('@name or public key').fill(getPublicKey(other));
		await settings.getByRole('button', { name: 'Block', exact: true }).click();
		await settings.getByRole('button', { name: 'Unblock', exact: true }).waitFor();
		await t.page.keyboard.press('Escape');
		await t.page.getByText('A comment by someone you blocked', { exact: true }).waitFor();
		await t.page.getByText('my reply').waitFor();
		assert.equal(await t.page.getByText('their comment').count(), 0);
		await t.page.getByText('1 comment by someone you blocked').waitFor();
		await t.page.getByRole('button', { name: 'Show', exact: true }).click();
		await t.page.getByText('their comment').waitFor();

		await t.page.getByRole('button', { name: /^Like/ }).click();
		const like = await published(mine(7));
		assert.equal(like.content, '+');
		await t.page.getByRole('button', { name: /^Liked\s*1$/ }).waitFor();
		await t.page.reload();
		await t.page.getByRole('button', { name: /^Liked\s*1$/ }).click();
		await published(mine(5), (event) => event.tags.some(([, value]) => value === like.id));
		await t.page.getByRole('button', { name: /^Like\s*0$/ }).waitFor();

		await t.page.getByRole('button', { name: 'Delete', exact: true }).click();
		await t.page.getByRole('dialog').getByRole('button', { name: 'Delete', exact: true }).click();
		await published(mine(5), (event) => event.tags.some(([, value]) => value === reply.id));
		await t.page.getByText('my reply').waitFor({ state: 'detached' });
		noErrors();
	});
});
