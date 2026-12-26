import { bytesToBase64 } from '$lib/base64';
import { m } from '$lib/paraglide/messages.js';
import { notify } from '$lib/state/notifications.svelte';
import { isWailsDesktop, saveFile } from '$lib/wails';

/** Saves a file: a browser download on the web, the native dialog in Wails,
 *  where the Linux webview ignores `<a download>`. */
export async function downloadFile(data: string | Uint8Array<ArrayBuffer> | Blob, filename: string): Promise<void> {
	const blob = data instanceof Blob ? data : new Blob([data]);
	if (isWailsDesktop()) {
		const error = await saveFile(filename, bytesToBase64(new Uint8Array(await blob.arrayBuffer())));
		if (error) throw new Error(error);
		return;
	}
	const url = URL.createObjectURL(blob);
	const a = document.createElement('a');
	a.href = url;
	a.download = filename;
	a.click();
	URL.revokeObjectURL(url);
}

/** Builds and saves a file, telling the user if either step fails. */
export async function exportFile(
	build: () => string | Blob | Promise<string | Blob>,
	filename: string
): Promise<void> {
	try {
		await downloadFile(await build(), filename);
	} catch (error) {
		const message = error instanceof Error ? error.message : String(error);
		notify(m.data_tab_export_failed({ message }), { kind: 'error' });
	}
}

export function safeFilename(name: string, fallback: string): string {
	return name.replace(/[^a-z0-9_-]+/gi, '_') || fallback;
}
