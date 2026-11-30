import adapter from '@sveltejs/adapter-static';

/** @type {NonNullable<Parameters<typeof import('@sveltejs/kit/vite').sveltekit>[0]>} */
const config = {
	adapter: adapter({
		fallback: 'index.html'
	}),
	alias: {
		$lib: 'src/lib'
	},
	compilerOptions: {
		experimental: {
			async: true
		}
	},
	dynamicCompileOptions: ({ filename }) =>
		filename.includes('node_modules') ? undefined : { runes: true }
};

export default config;
