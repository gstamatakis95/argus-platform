import type { Env as EdgeEnv } from "../src/env.ts";

declare global {
	namespace Cloudflare {
		interface Env extends EdgeEnv {
			/** Base URL of the mock EventStreams server started by vitest.config.ts. */
			MOCK_STREAM_BASE: string;
		}
	}
}
