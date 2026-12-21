import { createExecutionContext, waitOnExecutionContext } from "cloudflare:test";
import { env } from "cloudflare:workers";
import { beforeEach, describe, expect, it } from "vitest";
import type { Env } from "../src/env.ts";
import { isAccessPath } from "../src/gateway/access.ts";
import { handle } from "../src/index.ts";
import { resetMemoryLimits } from "../src/limits.ts";
import { fakeOrigin } from "./helpers.ts";

async function call(request: Request, overrides: Partial<Env> = {}): Promise<Response> {
	const ctx = createExecutionContext();
	const response = await handle(request, { ...env, RL: undefined, ...overrides } as Env, ctx);
	await waitOnExecutionContext(ctx);
	return response;
}

beforeEach(() => resetMemoryLimits());

describe("access service routes", () => {
	it("recognises the access paths only", () => {
		expect(isAccessPath("/access/")).toBe(true);
		expect(isAccessPath("/access/js/main.js")).toBe(true);
		expect(isAccessPath("/argus.access.v1.AccessService/Me")).toBe(true);
		expect(isAccessPath("/stub-idp/oauth2/authorize")).toBe(true);
		expect(isAccessPath("/accessories")).toBe(false);
		expect(isAccessPath("/ui/ontology")).toBe(false);
	});

	it("passes calls through with method, body, query and Authorization, without the API token", async () => {
		const access = fakeOrigin(() => new Response('{"user":{}}', { headers: { "content-type": "application/json" } }));
		const origin = fakeOrigin();
		const res = await call(
			new Request("https://edge.test/argus.access.v1.AccessService/Me?x=1", {
				method: "POST",
				body: "{}",
				headers: { authorization: "Bearer id-token", "content-type": "application/json" },
			}),
			{
				ACCESS: access.fetcher,
				ACCESS_URL: "http://access:8790",
				ORIGIN: origin.fetcher,
				EDGE_API_TOKEN: "s3cret",
				ORIGIN_SHARED_SECRET: "edge-secret",
			},
		);
		expect(res.status).toBe(200);
		expect(res.headers.get("x-request-id")).toBeTruthy();
		expect(origin.seen).toHaveLength(0);
		const [seen] = access.seen;
		expect(seen?.url).toBe("http://access:8790/argus.access.v1.AccessService/Me?x=1");
		expect(seen?.method).toBe("POST");
		expect(seen?.headers.get("authorization")).toBe("Bearer id-token");
		expect(seen?.headers.get("x-argus-edge-auth")).toBe("edge-secret");
		expect(await seen?.text()).toBe("{}");
	});

	it("serves the screens and, in env local, the stub issuer", async () => {
		const access = fakeOrigin();
		const o = { ACCESS: access.fetcher, ACCESS_URL: "http://access:8790" };
		expect((await call(new Request("https://edge.test/access/config.json"), o)).status).toBe(200);
		expect((await call(new Request("https://edge.test/stub-idp/oauth2/authorize?state=s"), o)).status).toBe(200);
		expect(access.seen.map((r) => new URL(r.url).pathname)).toEqual([
			"/access/config.json",
			"/stub-idp/oauth2/authorize",
		]);
		const bare = await call(new Request("https://edge.test/access"), o);
		expect(bare.status).toBe(308);
		expect(bare.headers.get("location")).toBe("https://edge.test/access/");
	});

	it("hides the stub issuer outside env local", async () => {
		const access = fakeOrigin();
		const res = await call(new Request("https://edge.test/stub-idp/oauth2/authorize"), {
			ACCESS: access.fetcher,
			ACCESS_URL: "http://access:8790",
			EDGE_ENV: "dev",
		});
		expect(res.status).toBe(404);
		expect(access.seen).toHaveLength(0);
	});

	it("answers 404 in the edge's error shape when ACCESS_URL is unset", async () => {
		const res = await call(new Request("https://edge.test/access/"), { ACCESS_URL: "" });
		expect(res.status).toBe(404);
		expect(await res.json()).toMatchObject({ error: { code: "not_found" } });
	});
});
