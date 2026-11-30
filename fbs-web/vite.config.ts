import devtoolsJson from 'vite-plugin-devtools-json';
import tailwindcss from '@tailwindcss/vite';
import { sveltekit } from '@sveltejs/kit/vite';
import { defineConfig } from 'vite';
import kitConfig from './kit.config.js';

export default defineConfig({
	plugins: [tailwindcss(), devtoolsJson(), sveltekit(kitConfig)]
});
