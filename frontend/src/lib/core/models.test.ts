import { describe, expect, it } from 'vitest';
import { nameOf, parseName } from './models';

describe('names of models', () => {
	it('are split into repository and quantization', () => {
		expect(parseName('hf.co/a/B-3.2-GGUF:Q8_0')).toEqual({ repo: 'a/B-3.2-GGUF', quant: 'Q8_0' });
		expect(parseName(' https://huggingface.co/a/b ')).toEqual({ repo: 'a/b', quant: 'Q4_K_M' });
		for (const other of ['llama3.2', 'hf.co/a', 'hf.co/a/b/c', 'https://example.com/a/b', 'hf.co/a/b:c d']) {
			expect(parseName(other)).toBeNull();
		}
	});

	it('are recognized in addresses of files', () => {
		const file = (name: string) => nameOf(`https://huggingface.co/a/b/resolve/main/${name}.gguf`);
		expect(file('Llama-3.2-3B-Instruct-Q4_K_M')).toBe('hf.co/a/b:Q4_K_M');
		expect(file('sub/model.IQ3_XS')).toBe('hf.co/a/b:IQ3_XS');
		expect(file('big-Q8_0-00001-of-00003')).toBe('hf.co/a/b:Q8_0');
		expect(file('model-f16')).toBe('hf.co/a/b:f16');
		expect(file('model')).toBe('https://huggingface.co/a/b/resolve/main/model.gguf');
		expect(nameOf('https://example.com/x-Q4_0.gguf')).toBe('https://example.com/x-Q4_0.gguf');
	});
});
