/** Downloads a model, or is null if none can. Like pullCommand in
 *  tui/aiproblem.go. */
export function pullCommand(model: string): string | null {
	const name = model.trim();
	return /^\w[\w.:/-]*$/.test(name) ? `ollama pull ${name}` : null;
}
