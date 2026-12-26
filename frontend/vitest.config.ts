import { defineConfig } from 'vitest/config';
import { svelte } from '@sveltejs/vite-plugin-svelte';
import path from 'node:path';

export default defineConfig({
	plugins: [svelte()],
	test: {
		include: ['src/**/*.test.ts'],
		// putDocument()'s 3s ack-timeout fallback (see document.ts) means a
		// handful of publishes per test can exceed vitest's 5s default.
		testTimeout: 15000
	},
	resolve: {
		alias: [
			{ find: '$app/environment', replacement: path.resolve(__dirname, 'src/test/mocks/app-environment.ts') },
			{ find: '$app/navigation', replacement: path.resolve(__dirname, 'src/test/mocks/app-navigation.ts') },
			// Node has no workers, so tests run the core directly.
			{ find: /^\$lib\/core$/, replacement: path.resolve(__dirname, 'src/lib/core/testCore.ts') },
			{ find: '$lib', replacement: path.resolve(__dirname, 'src/lib') }
		]
	}
});
