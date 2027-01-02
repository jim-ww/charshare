import type { ProviderConfig } from '$lib/types';
import { isWailsDesktop } from '$lib/wails';
import { pullCommand } from './ollama';
import { m } from '$lib/paraglide/messages.js';

export interface AiProblem {
	message: string;
	/** The original error, if it says more. */
	details?: string;
	/** Whether the AI settings are where to fix it. */
	settings: boolean;
}

/** Whether the user chooses the server. The core keeps an address, which is
 *  empty, for the other providers as well. */
const hasAddress = (provider: ProviderConfig) => provider.provider === 'ollama' || provider.provider === 'openai_compatible';

function address(provider: ProviderConfig): string {
	return 'baseUrl' in provider ? provider.baseUrl.trim() : '';
}

export function providerLabel(provider: ProviderConfig['provider']): string {
	return {
		openrouter: m.ai_tab_provider_openrouter,
		ollama: m.ai_tab_provider_ollama,
		huggingface: m.ai_tab_provider_huggingface,
		openai_compatible: m.ai_tab_provider_openai_compatible,
		browser: m.ai_tab_provider_browser
	}[provider]();
}

function providerName(provider: ProviderConfig): string {
	return provider.provider === 'openai_compatible' ? address(provider) : providerLabel(provider.provider);
}

const isLocal = (url: string): boolean => /^https?:\/\/(localhost|127\.0\.0\.1|\[::1\])(?=[:/]|$)/i.test(url);

function describeUnreachable(provider: ProviderConfig, page: URL | null): string {
	if (provider.provider === 'browser') return m.ai_error_refused({ provider: providerName(provider) });
	const url = address(provider);
	if (!hasAddress(provider)) {
		return m.ai_error_unreachable_service({ provider: providerName(provider) });
	}
	if (!page) return m.ai_error_unreachable({ address: url });
	// Browsers only tell pages that a request failed, not why.
	if (page.protocol === 'https:' && /^http:/i.test(url) && !isLocal(url)) {
		return m.ai_error_insecure({ address: url });
	}
	return provider.provider === 'ollama'
		? m.ai_error_unreachable_ollama_web({ address: url, origin: page.origin })
		: m.ai_error_unreachable_web({ address: url, origin: page.origin });
}

function describeStatus(status: number, body: string, provider: ProviderConfig): string {
	const name = providerName(provider);
	if (/model/i.test(body) && (status === 404 || /not (found|exist|a valid|supported)|no such|invalid|does not exist/i.test(body))) {
		const message = m.ai_error_model({ provider: name, model: provider.model });
		const command = provider.provider === 'ollama' ? pullCommand(provider.model) : null;
		return command ? `${message} ${m.ai_error_model_install({ command })}` : message;
	}
	// There is no key to enter for these.
	const keyless = provider.provider === 'ollama' || provider.provider === 'browser';
	if ((status === 401 || status === 403) && !keyless) {
		return !provider.apiKey.trim() ? m.ai_error_no_key({ provider: name }) : m.ai_error_key({ provider: name });
	}
	if (status === 402) return m.ai_error_credit({ provider: name });
	if (status === 404) return m.ai_error_not_found({ provider: name });
	if (status === 429) return m.ai_error_busy({ provider: name });
	return m.ai_error_refused({ provider: name });
}

/** What the core found out about an AI server, see Problem in core/ai. */
export interface FailedCheck {
	problem: 'unreachable' | 'unauthorized' | 'model' | 'address' | 'other';
	message: string;
}

const currentPage = () => (isWailsDesktop() || typeof location === 'undefined' ? null : new URL(location.href));

/** Explains why testing the AI settings failed. */
export function describeFailedCheck({ problem, message }: FailedCheck, provider: ProviderConfig, page = currentPage()): AiProblem {
	const explained = (text: string): AiProblem => ({ message: text, details: message, settings: true });
	if (hasAddress(provider) && !address(provider)) return explained(m.ai_error_no_address());
	if (problem === 'unreachable') return explained(describeUnreachable(provider, page));
	if (problem === 'address') return explained(m.ai_error_not_found({ provider: providerName(provider) }));
	const known = describeAiError(new Error(message), provider, page);
	return known.details ? known : explained(m.ai_error_refused({ provider: providerName(provider) }));
}

/** Explains why an AI request failed, for people who may never have set one
 *  up. The core's errors are recognized by their text, which the tests get
 *  from the core. `page` is null outside of browsers. */
export function describeAiError(error: unknown, provider: ProviderConfig, page: URL | null = currentPage()): AiProblem {
	const text = error instanceof Error ? error.message : String(error);
	const explained = (message: string): AiProblem => ({ message, details: text, settings: true });
	if (/^no AI server answers at/.test(text)) return explained(m.ai_error_not_found({ provider: providerName(provider) }));
	if (/took longer than the request timeout/.test(text)) return explained(m.ai_error_timeout({ provider: providerName(provider) }));
	const failed = /request failed: ([\s\S]*)$/.exec(text);
	if (!failed) {
		if (/stopped responding/.test(text)) return explained(m.ai_error_interrupted({ provider: providerName(provider) }));
		return { message: m.error_generic({ message: text }), settings: false };
	}
	if (provider.provider === 'openai_compatible' && !address(provider)) return explained(m.ai_error_no_address());
	const status = /^(\d{3})\b\s*([\s\S]*)$/.exec(failed[1]);
	if (status) return explained(describeStatus(Number(status[1]), status[2], provider));
	// Errors during a reply come from the server, others from the connection.
	const connection = /fetch|networkerror|load failed|dial |lookup |connect|refused|no such host|unsupported protocol|\burl\b|tls:|x509|EOF|reset/i;
	return explained(
		connection.test(failed[1]) ? describeUnreachable(provider, page) : m.ai_error_refused({ provider: providerName(provider) })
	);
}
