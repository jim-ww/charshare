import { isWailsDesktop } from '$lib/wails';

/** Downloads a model, or is null if none can. Like pullCommand in
 *  tui/aiproblem.go. */
export function pullCommand(model: string): string | null {
	const name = model.trim();
	return /^\w[\w.:/-]*$/.test(name) ? `ollama pull ${name}` : null;
}

/** Whether Ollama refuses requests from this page unless the user allows its
 *  origin. It allows local ones and programs that aren't browsers. */
export function needsOllamaOrigin(): boolean {
	return !isWailsDesktop() && !['localhost', '127.0.0.1', '0.0.0.0'].includes(location.hostname);
}
