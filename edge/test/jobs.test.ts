import { env } from "cloudflare:workers";
import { describe, expect, it } from "vitest";
import type { Env } from "../src/env.ts";
import { fileJob, MAX_EVENT_BYTES } from "../src/jobs.ts";
import type { SourceEvent } from "../src/source-event.ts";
import { fakeOrigin } from "./helpers.ts";
import { validate } from "./schema.ts";

const event: SourceEvent = {
	schema_version: 1,
	source: "wikidata",
	wiki: "wikidatawiki",
	page_id: 1,
	title: "Q182477",
	namespace: 0,
	rev_id: 2400000003,
	parent_rev_id: 2400000002,
	rev_dt: "2026-12-01T00:00:00Z",
	sha1: null,
	bot: false,
	user: "anonymous",
	comment: "",
	kind: "edit",
	event_id: "e-1",
	raw: {},
	first_rev_id: 2400000003,
	revs_in_burst: 1,
};

function withOrigin(status: number) {
	const origin = fakeOrigin(() => new Response('{"created":true}', { status }));
	const e = { ...env, ORIGIN: origin.fetcher, ORIGIN_URL: "https://origin.test/base", ORIGIN_SHARED_SECRET: "s" };
	return { origin, env: e as Env };
}

describe("filing tap events as jobs on the origin", () => {
	it("POSTs the SourceEvent to /internal/jobs with the shared secret", async () => {
		const { origin, env: e } = withOrigin(202);
		await fileJob(e, event);
		expect(origin.seen).toHaveLength(1);
		const req = origin.seen[0];
		expect(req?.method).toBe("POST");
		expect(req?.url).toBe("https://origin.test/base/internal/jobs");
		expect(req?.headers.get("x-argus-edge-auth")).toBe("s");
		const body = (await req?.json()) as SourceEvent;
		expect(body).toMatchObject({ source: "wikidata", event_id: "e-1", revs_in_burst: 1 });
		expect(validate(body)).toEqual([]);
	});

	it("throws when the origin refuses, so the debouncer's alarm retries", async () => {
		const { env: e } = withOrigin(503);
		await expect(fileJob(e, event)).rejects.toThrow("HTTP 503");
	});

	it("replaces an oversized raw payload by a stub", async () => {
		const { origin, env: e } = withOrigin(202);
		await fileJob(e, { ...event, raw: { blob: "x".repeat(MAX_EVENT_BYTES) } });
		const body = (await origin.seen[0]?.json()) as SourceEvent;
		expect(body.raw).toEqual({ truncated: true, event_id: "e-1" });
	});
});
