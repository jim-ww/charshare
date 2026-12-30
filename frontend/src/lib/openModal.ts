/** Marks the page while a dialog is open, for the rule in vite.config.ts that
 *  keeps it from scrolling then. */
export function markOpenModal(): void {
	const root = document.documentElement;
	let modal: HTMLDialogElement | null = null;
	const observer = new MutationObserver(update);

	function watch(): void {
		observer.disconnect();
		// It can also be removed while it's open.
		observer.observe(document, { subtree: true, attributeFilter: ['open'], childList: modal !== null });
	}

	function update(): void {
		if (modal?.open && modal.isConnected) return;
		const before = modal;
		modal = document.querySelector<HTMLDialogElement>('dialog.modal[open]');
		if ((modal === null) === (before === null)) return;
		root.toggleAttribute('data-modal-open', modal !== null);
		watch();
	}

	watch();
}
