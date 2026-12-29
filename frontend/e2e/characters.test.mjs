import assert from 'node:assert/strict';
import { it } from 'node:test';
import { CHARACTER, inEachBrowser, origin, seedPage } from './setup.mjs';

inEachBrowser((t) => {
	const button = (name) => t.page.getByRole('button', { name, exact: true });

	it('goes through the form in reading order on phones', async () => {
		await t.page.setViewportSize({ width: 390, height: 800 });
		await t.page.goto(`${origin}/characters/new`);
		await t.page.getByLabel('Name', { exact: true }).focus({ timeout: 20_000 });
		const top = () => t.page.evaluate(() => document.activeElement.getBoundingClientRect().top + scrollY);
		let last = await top();
		while (!(await t.page.evaluate(() => document.activeElement.type === 'submit'))) {
			await t.page.keyboard.press('Tab');
			const next = await top();
			assert.ok(next > last - 40, `${next} after ${last}`); // some are in one row
			last = next;
		}
	});

	it('takes several tags at once, and only loads finished image addresses', async () => {
		await seedPage(t.page, { 'charshare:my-characters': { 'pk:id': { id: 'pk:id', published: false, character: CHARACTER } } });
		await t.page.goto(`${origin}/characters/new`);
		await t.page.getByText('Tags (comma-separated)').click({ timeout: 20_000, force: true });
		await t.page.locator('.collapse input[type=checkbox]').first().check({ force: true });
		const tags = t.page.locator('form form input');
		await tags.fill('Botanist, slice of life');
		await tags.press('Enter');
		await t.page.locator('.badge', { hasText: 'slice-of-life' }).first().waitFor();
		await t.page.locator('.badge', { hasText: /^\s*botanist\s*$/ }).first().waitFor();

		const requested = [];
		await t.context.route('**/picture**', (route) => {
			requested.push(new URL(route.request().url()).pathname);
			return route.abort();
		});
		await t.page.getByText(/^Media URLs/).locator('..').locator('input[type=checkbox]').check({ force: true });
		await button('+ Add media').click();
		const address = t.page.getByPlaceholder('https://…');
		await address.pressSequentially('http://127.0.0.1/picture.png');
		assert.deepEqual(requested, []);
		await address.blur();
		await t.page.waitForTimeout(500);
		assert.deepEqual([...new Set(requested)], ['/picture.png']);

		await t.page.getByRole('link', { name: 'Chats' }).first().click();
		await button('Leave and lose it').click();
		await t.page.waitForURL(/chats/);
	});
});
