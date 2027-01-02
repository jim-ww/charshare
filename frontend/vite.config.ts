import { paraglideVitePlugin } from '@inlang/paraglide-js';
import devtoolsJson from 'vite-plugin-devtools-json';
import tailwindcss from '@tailwindcss/vite';
import { sveltekit } from '@sveltejs/kit/vite';
import { defineConfig, type Plugin } from 'vite';

// build.rollupOptions.external (below) only affects the production build —
// the dev server has its own separate module-resolution pipeline and doesn't
// consult it, so `wails3 dev` needs this same "leave it alone, the webview
// serves it at runtime" behavior applied here too, or it 500s trying to
// resolve /wails/runtime.js as a real file.
function wailsRuntimeExternal(): Plugin {
	return {
		name: 'wails-runtime-external',
		resolveId(source) {
			if (source === '/wails/runtime.js') return { id: source, external: true };
		}
	};
}

/** Leaves out rules of daisyUI that make long pages slow, as browsers check
 *  much of the page again whenever an element is added:
 *  - `:root:has(…)`, one for each theme, for a checkbox that this app doesn't
 *    use, and one for open dialogs, which openModal.ts marks instead
 *  - `> :nth-child(…)` without a class, for toggles with icons. The ones here
 *    are plain checkboxes. */
function withoutSlowRules(): Plugin {
	return {
		name: 'without-slow-rules',
		enforce: 'pre', // but after Tailwind
		transform(code, id) {
			if (!/\.css($|\?)/.test(id)) return;
			return {
				code: code
					.replace(/:root:has\(input\.theme-controller[^)]*\),\s*/g, '')
					.replace(/:root:has\([^{;}]*\.modal\[open\][^{;}]*\{/g, ':root[data-modal-open] {')
					.replace(/>\s*\*?:nth-child\(/g, '> .unused:nth-child('),
				map: null
			};
		}
	};
}

export default defineConfig({
	server: {
		// wails3 dev serves frontend/bindings/**/*.ts live and unbundled (see
		// build.rollupOptions comment below) — make sure Vite's dev-server
		// file-serving guard explicitly covers the whole repo, not just
		// whatever workspace root it auto-detects, so that directory is never
		// rejected as outside the allowed serving root.
		fs: {
			allow: ['..']
		}
	},
	plugins: [
		wailsRuntimeExternal(),
		tailwindcss(),
		withoutSlowRules(),
		sveltekit(),
		devtoolsJson(),
		paraglideVitePlugin({ project: './project.inlang', outdir: './src/lib/paraglide' })
	],
	optimizeDeps: {
		// @huggingface/transformers ships its own WASM/worker asset loading
		// that the dep-optimizer's pre-bundling breaks; excluded per the
		// library's documented Vite setup.
		exclude: ['@huggingface/transformers']
	},
	worker: {
		format: 'es' // so that the core's worker can load what runs models later
	},
	build: {
		rollupOptions: {
			// The Wails v3 runtime is served at this fixed path by the desktop
			// webview's asset server at actual runtime — it never exists on disk
			// (frontend/bindings/**/*.ts import it statically), so bundling must
			// leave it alone rather than trying to resolve/inline it. Harmless
			// for the plain website build too: nothing reaches this import
			// unless wails.ts has already confirmed it's running inside Wails.
			external: ['/wails/runtime.js']
		}
	}
});
