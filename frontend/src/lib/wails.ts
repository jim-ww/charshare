/** Wails only exists inside the desktop webview — a no-op everywhere else
 *  (plain `pnpm dev`, tests, browsers). Detected via the "wails.io" User-Agent
 *  fragment that Wails v3 sets on every platform's webview (see
 *  pkg/application/webview_window_{darwin,windows,linux_cgo_gtk3}.go), which
 *  is synchronous and import-free — unlike v2's `window.go`/`window.runtime`
 *  globals, v3's generated service bindings and runtime are only reachable
 *  by importing "/wails/runtime.js" and `frontend/bindings/...`, which this
 *  file only does once it already knows it's running inside Wails. Trying to
 *  import them unconditionally would make Vite try to resolve those Wails-
 *  served paths in the plain website build too. */

export function isWailsDesktop(): boolean {
	return typeof navigator !== "undefined" && navigator.userAgent.includes("wails.io");
}

// Hand-written types for the two runtime module (`/wails/runtime.js`) exports
// this file needs, rather than depending on the `@wailsio/runtime` npm
// package just for types — same approach v2's wails.ts took with its
// window.go/window.runtime interfaces.
interface WailsRuntimeModule {
	Events: {
		On(eventName: string, callback: (event: { data: unknown }) => void): () => void;
	};
	Browser: {
		OpenURL(url: string): Promise<void>;
	};
	Window: {
		Reload(): Promise<void>;
	};
}

type CharshareAppBindings = typeof import("../../bindings/charshare/app");

// A transient failure (e.g. the webview's internal asset server not yet
// ready to serve this module on a cold start) must not get cached forever —
// only cache the resolved module, so a failed first call doesn't permanently
// break every later one for the rest of the session.
let appModule: Promise<CharshareAppBindings> | null = null;
function loadApp(): Promise<CharshareAppBindings> {
	if (!appModule) {
		appModule = import("../../bindings/charshare/app").catch((err: unknown) => {
			appModule = null;
			throw err;
		});
	}
	return appModule;
}

// A variable (rather than a string literal) keeps TypeScript from trying to
// statically resolve this Wails-served, not-on-disk path as a module
// specifier — the /* @vite-ignore */ does the equivalent for Vite's bundler.
const RUNTIME_URL = "/wails/runtime.js";

let runtimeModule: Promise<WailsRuntimeModule> | null = null;
function loadRuntime(): Promise<WailsRuntimeModule> {
	if (!runtimeModule) {
		runtimeModule = (import(/* @vite-ignore */ RUNTIME_URL) as Promise<WailsRuntimeModule>).catch(
			(err: unknown) => {
				runtimeModule = null;
				throw err;
			}
		);
	}
	return runtimeModule;
}

export async function startProxyImportServer(): Promise<string> {
	const App = await loadApp();
	return App.StartProxyImportServer();
}

export async function stopProxyImportServer(): Promise<string> {
	const App = await loadApp();
	return App.StopProxyImportServer();
}

/** Saves data to disk via a native "Save As" dialog — the webview's
 *  `<a download>`/blob-URL trick has no browser chrome to catch downloads in
 *  Wails' Linux webkit backend, so it's a no-op there. Returns an error
 *  message on failure, or "" on success/cancel. */
export async function saveFile(filename: string, base64Data: string): Promise<string> {
	const App = await loadApp();
	return App.SaveFile(filename, base64Data);
}

/** Runs a Go core operation natively. Returns [output JSON, error message]. */
export async function coreCall(
	operation: string,
	input: string,
	{ signal, onEvent }: { signal?: AbortSignal; onEvent?: (event: never) => void } = {}
): Promise<[string, string]> {
	const App = await loadApp();
	const id = crypto.randomUUID();
	let running = true;
	let unsubscribe = () => {};
	// One at a time, to keep the order.
	let received = Promise.resolve();
	const receive = () => {
		received = received.then(async () => {
			for (const event of (await App.CoreEvents(id)) ?? []) onEvent?.(JSON.parse(event) as never);
		});
		return received;
	};
	if (onEvent) {
		const { Events } = await loadRuntime();
		unsubscribe = Events.On("core:event", ({ data }) => {
			if (data === id) void receive();
		});
	}
	// Not Wails' own cancellation, as that doesn't wait for the call to save
	// what it has.
	const cancel = async () => {
		// Requests can overtake each other, so the call may not have started.
		while (running && !(await App.CoreCancel(id))) await new Promise((resolve) => setTimeout(resolve, 50));
	};
	signal?.addEventListener("abort", cancel);
	try {
		const call = App.CoreCall(id, operation, input, onEvent !== undefined);
		if (signal?.aborted) void cancel();
		const result = await call;
		if (onEvent) await receive();
		return result;
	} finally {
		running = false;
		signal?.removeEventListener("abort", cancel);
		unsubscribe();
	}
}

/** Stores the local-data encryption passphrase in the OS credential store
 *  (Keychain/Credential Manager/Secret Service), so the desktop build can
 *  unlock without prompting on every launch. Throws on failure. */
export async function secretServiceSet(passphrase: string): Promise<void> {
	const App = await loadApp();
	const err = await App.SecretServiceSet(passphrase);
	if (err) throw new Error(err);
}

/** Reads back a passphrase saved via {@link secretServiceSet}. Returns
 *  `null` if nothing has been stored (not an error — e.g. first launch, or
 *  the user never opted in). Throws on any other failure. */
export async function secretServiceGet(): Promise<string | null> {
	const App = await loadApp();
	const [passphrase, err] = await App.SecretServiceGet();
	if (err) throw new Error(err);
	return passphrase || null;
}

/** Removes a stored passphrase, e.g. when the user disables encryption or
 *  turns off "remember on this device". Throws on failure. */
export async function secretServiceDelete(): Promise<void> {
	const App = await loadApp();
	const err = await App.SecretServiceDelete();
	if (err) throw new Error(err);
}

/** Opens a URL in the user's default system browser. Plain `<a
 *  target="_blank">` clicks don't reliably escape Wails' webview (notably
 *  webkitgtk on Linux), so external links must go through this instead. */
export async function openURL(url: string): Promise<void> {
	const { Browser } = await loadRuntime();
	await Browser.OpenURL(url);
}

/** Reloads the current window through Wails' own native runtime call rather
 *  than `location.reload()` — the app is served from a custom wails.localhost
 *  scheme that a plain browser-side reload can't always re-navigate to (see
 *  PullToRefresh.svelte for the same caveat). Use this anywhere a change
 *  (e.g. the relay list in NetworkTab) needs a full restart of the app's
 *  init sequence to take effect. */
export async function reloadWindow(): Promise<void> {
	const { Window } = await loadRuntime();
	await Window.Reload();
}

/** Svelte action for `<a target="_blank">` links to external sites: routes
 *  the click through {@link openURL} inside the Wails desktop build, and is
 *  a no-op everywhere else (the browser's normal navigation handles it). */
export function externalLink(node: HTMLAnchorElement) {
	if (!isWailsDesktop()) return;
	function onClick(e: MouseEvent) {
		e.preventDefault();
		void openURL(node.href);
	}
	node.addEventListener("click", onClick);
	return {
		destroy() {
			node.removeEventListener("click", onClick);
		},
	};
}

interface ProxyImportChunk {
	requestId: string;
	index: number;
	total: number;
	data: string;
}

/** Subscribes to raw chat-completion request bodies forwarded by the local
 *  import server (see proxyimport.go). Returns an unsubscribe function; since
 *  the subscription itself is async (the runtime module has to load first),
 *  this returns immediately and unsubscribes once that resolves.
 *
 *  The Go side splits each request body into small chunked events rather
 *  than emitting it as one payload — a long real conversation's body can run
 *  well past 100KB (JanitorAI resends the whole growing history every turn),
 *  and emitting that in one event reliably crashed the webview inside Wails'
 *  own (alpha-stage) event bridge before any of our own code even ran. This
 *  reassembles those chunks by requestId before handing the caller the full
 *  original string, so callers don't need to know chunking happens at all. */
export function onProxyImportReceived(handler: (raw: string) => void): () => void {
	let unsubscribe: (() => void) | null = null;
	let cancelled = false;
	const pending = new Map<string, (string | undefined)[]>();
	void loadRuntime().then(({ Events }) => {
		if (cancelled) return;
		unsubscribe = Events.On("proxy-import:received", (event) => {
			let chunk: ProxyImportChunk;
			try {
				chunk = JSON.parse(event.data as string);
			} catch {
				return;
			}
			// `new Array(n)` would create a sparse array of holes rather than
			// actual `undefined` values — every()/some() skip holes entirely,
			// so the completion check below would trivially (and wrongly)
			// pass after just the first chunk. `.fill(undefined)` forces real
			// elements to exist at every index.
			const parts = pending.get(chunk.requestId) ?? new Array(chunk.total).fill(undefined);
			parts[chunk.index] = chunk.data;
			pending.set(chunk.requestId, parts);
			if (parts.every((p) => p !== undefined)) {
				pending.delete(chunk.requestId);
				handler(parts.join(""));
			}
		});
	});
	return () => {
		cancelled = true;
		unsubscribe?.();
	};
}
