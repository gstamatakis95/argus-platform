import { cloudflareTest } from "@cloudflare/vitest-plugin";
import { defineConfig } from "vitest/config";
// @ts-expect-error: a plain Node ES module without type declarations.
import { startMockStream } from "./scripts/mock-stream.mjs";

/**
 * The tests load env `local` of wrangler.jsonc (no account, no remote bindings). The mock EventStreams server is
 * started here, in Node, before the Workers runtime; the tap reaches it over 127.0.0.1. Its URL asks the mock to
 * drop every connection after 12 events and not to hold the stream open, so the resume test sees a disconnect.
 */
const mock = (await startMockStream({ port: 0 })) as { server: { unref(): void }; port: number };
mock.server.unref();
const MOCK_BASE = `http://127.0.0.1:${mock.port}`;

export default defineConfig({
	plugins: [
		cloudflareTest({
			wrangler: { configPath: "./wrangler.jsonc", environment: "local" },
			remoteBindings: false,
			miniflare: {
				bindings: {
					WIKI_STREAM_URL: `${MOCK_BASE}/v2/stream/recentchange?drop_after=12&hold=0`,
					MOCK_STREAM_BASE: MOCK_BASE,
					TAP_AUTOSTART: "false",
				},
			},
		}),
	],
	test: {
		include: ["test/**/*.test.ts"],
		testTimeout: 20_000,
	},
});
