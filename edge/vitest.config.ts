import { cloudflareTest } from "@cloudflare/vitest-plugin"
import { defineConfig } from "vitest/config"

/** The tests load env `local` of wrangler.jsonc (no account, no remote bindings). */
export default defineConfig({
	plugins: [
		cloudflareTest({ wrangler: { configPath: "./wrangler.jsonc", environment: "local" }, remoteBindings: false }),
	],
	test: {
		include: ["test/**/*.test.ts"],
		testTimeout: 20_000,
	},
})
