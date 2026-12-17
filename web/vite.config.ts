import adapter from '@sveltejs/adapter-static';
import { sveltekit } from '@sveltejs/kit/vite';
import { defineConfig } from 'vitest/config';

// The Go server that `just dev` starts. The dev server forwards the API and sign-in
// to it, so the browser sees one origin: http://localhost:5173.
const goServer = 'http://localhost:8081';

export default defineConfig({
	plugins: [
		// SvelteKit 3 takes its settings here; it refuses a svelte.config.js.
		sveltekit({
			// A single-page app: every route renders in the browser, and the Go
			// server answers unknown paths with index.html.
			adapter: adapter({ fallback: 'index.html' }),
			csp: {
				mode: 'hash',
				directives: {
					'default-src': ['self'],
					'img-src': ['self', 'https:', 'data:'],
					'connect-src': ['self'],
					'base-uri': ['self'],
					'object-src': ['none'],
					// Sign-in leaves the app by links and redirects, never by a
					// form, so forms may post only to this server.
					'form-action': ['self'],
					// SvelteKit's route announcer for screen readers hides itself
					// with a style attribute. This allows that one attribute and
					// no other inline style. The smoke test fails on a CSP error,
					// so a SvelteKit update that changes the style shows up there.
					'style-src': [
						'self',
						'unsafe-hashes',
						'sha256-S8qMpvofolR8Mpjy4kQvEm7m1q8clzU4dfDH0AmvZjo='
					]
				}
			}
		})
	],
	server: {
		port: 5173,
		strictPort: true,
		// IPv4, like the Go server and the fakes. Left to itself Node may listen
		// on [::1] only, which editor port forwarding (to 127.0.0.1) cannot reach.
		host: '127.0.0.1',
		// The Host and Origin headers pass through unchanged. `just dev` sets
		// MYFI_PUBLIC_URL to this dev server's origin, so the Go server's
		// Origin check accepts unsafe requests from the dev page.
		proxy: {
			'/api': goServer,
			'/auth': goServer
		}
	},
	test: {
		include: ['src/**/*.test.ts'],
		environment: 'node'
	}
});
