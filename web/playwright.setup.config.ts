/// <reference types="node" />
// First start of a brand-new installation: no administrator, no cluster. The
// spec starts its own PVMSS to read the setup code it prints. Run with
// `make e2e-setup`.
import { defineConfig, devices } from '@playwright/test';

export default defineConfig({
	testDir: './e2e-setup',
	workers: 1,
	reporter: 'list',
	use: { ...devices['Desktop Chrome'] }
});
