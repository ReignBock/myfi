import { defineConfig, devices } from '@playwright/test';

import { appURL as baseURL } from './e2e/constants';

// Every project runs in Chromium, the phone ones too (Pixel 7 emulation).
// The e2e server runs on http://localhost, and its session cookie is
// `__Host-myfi_session`, which must be Secure. Chromium treats
// http://localhost as a secure context and keeps Secure cookies there.
// Firefox and WebKit may drop them, so sign-in would fail for reasons the
// real https deployment never meets.
const phone = { ...devices['Pixel 7'] };
const desktop = { ...devices['Desktop Chrome'], viewport: { width: 1280, height: 800 } };

export default defineConfig({
	testDir: 'e2e',
	fullyParallel: true,
	forbidOnly: !!process.env.CI,
	retries: process.env.CI ? 1 : 0,
	reporter: process.env.CI ? [['list'], ['html', { open: 'never' }]] : 'list',
	use: {
		baseURL,
		trace: 'retain-on-failure',
		// The flake's font, whatever the machine has: the tests measure widths.
		launchOptions: { env: { ...process.env, FONTCONFIG_FILE: process.env.MYFI_E2E_FONTS } }
	},
	projects: [
		{ name: 'phone-dark', use: { ...phone, colorScheme: 'dark' } },
		{ name: 'phone-light', use: { ...phone, colorScheme: 'light' } },
		{ name: 'desktop-dark', use: { ...desktop, colorScheme: 'dark' } },
		{ name: 'desktop-light', use: { ...desktop, colorScheme: 'light' } }
	],
	webServer: {
		command: '../scripts/e2e-server.sh',
		url: `${baseURL}/readyz`,
		// Always start a fresh server: a running `just dev` uses other ports
		// and its own database, and a leftover e2e server may hold old data.
		reuseExistingServer: false,
		timeout: 180_000,
		stdout: 'ignore',
		stderr: 'pipe'
	}
});
