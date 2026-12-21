import { evictDurableObject, runInDurableObject } from "cloudflare:test";
import { env } from "cloudflare:workers";
import { beforeEach, describe, expect, it } from "vitest";
import type { PageDebouncer } from "../src/tap/page.ts";
import type { WikiTap } from "../src/tap/tap.ts";
import { recentChanges, trackedPages } from "./helpers.ts";

/**
 * The tap against the mock EventStreams server (scripts/mock-stream.mjs, started by vitest.config.ts). The stream
 * URL asks the mock to drop each connection after 12 events, so reading the 30-event fixture takes three sessions,
 * each resuming with Last-Event-ID.
 */

interface MockRequest {
	path: string;
	query: string;
	last_event_id: string | null;
	user_agent: string | null;
}

async function mockRequests(): Promise<MockRequest[]> {
	return (await (await fetch(`${env.MOCK_STREAM_BASE}/_mock/requests`)).json()) as MockRequest[];
}

function sseIdOf(index: number): string {
	const meta = recentChanges[index]?.meta as { topic: string; partition: number; offset: number };
	return JSON.stringify([
		{ topic: meta.topic, partition: meta.partition, offset: meta.offset },
		{ topic: "codfw.mediawiki.recentchange", partition: 0, offset: -1 },
	]);
}

function tap(name: string): DurableObjectStub<WikiTap> {
	return env.TAP.get(env.TAP.idFromName(name));
}

function page(name: string): DurableObjectStub<PageDebouncer> {
	return env.PAGE.get(env.PAGE.idFromName(name));
}

beforeEach(async () => {
	await fetch(`${env.MOCK_STREAM_BASE}/_mock/reset`, { method: "POST" });
});

describe("tap", () => {
	it("does not connect while nothing is tracked", async () => {
		const stub = tap("tap-empty");
		expect(await stub.runSession()).toMatchObject({ ended: "idle", frames: 0 });
		expect(await mockRequests()).toHaveLength(0);
	});

	it("validates the tracked set", async () => {
		const stub = tap("tap-validate");
		expect(await stub.setPages({ not: "a list" })).toMatchObject({ ok: false });
		expect(await stub.setPages([{ wiki: "enwiki" }])).toMatchObject({
			ok: false,
			error: expect.stringContaining("entry 0"),
		});
		expect(await stub.setPages(trackedPages)).toEqual({ ok: true, tracked: 8, wikipedia: 5, wikidata: 3 });
		expect((await stub.pages()).map((p) => p.title)).toContain("Nvidia Rubin");
	});

	it("resumes with Last-Event-ID after each disconnect, without loss or duplicates", async () => {
		const stub = tap("tap-resume");
		await stub.setPages(trackedPages);

		const first = await stub.runSession();
		expect(first.frames).toBe(12);
		expect((await stub.status()).last_event_id).toBe(sseIdOf(11));

		const second = await stub.runSession();
		expect(second.frames).toBe(12);
		const third = await stub.runSession();
		expect(third).toMatchObject({ frames: 6, ended: "eof" });

		const requests = await mockRequests();
		expect(requests.map((r) => r.last_event_id)).toEqual([null, sseIdOf(11), sseIdOf(23)]);
		expect(requests[0]?.user_agent).toBe("ArgusEdge/0.1 (local development)");
		expect(requests[0]?.query).toContain("drop_after=12");

		const status = await stub.status();
		expect(status.counts).toMatchObject({
			seen: 30,
			accepted: 13,
			skipped_canary: 2,
			skipped_bot: 2,
			skipped_untracked: 7,
			skipped_namespace: 4,
			skipped_kind: 2,
		});
		expect(first.accepted + second.accepted + third.accepted).toBe(13);
		expect(status.last_event_dt).toBe((recentChanges[29]?.meta as { dt?: string } | undefined)?.dt);
		expect(status.sessions).toBe(3);
		expect(status.connected).toBe(false);
		expect(status.lag_seconds).not.toBeNull();

		// Every accepted raw event is archived in R2, keyed by wiki, hour and revision.
		const listed = await env.RAW.list({ prefix: "raw/enwiki/2026/12/21/10/" });
		expect(listed.objects.map((o) => o.key)).toContain("raw/enwiki/2026/12/21/10/1300000203.json");
		const raw = await env.RAW.get("raw/enwiki/2026/12/21/10/1300000101.json");
		expect(((await raw?.json()) as { title?: string } | undefined)?.title).toBe("Apple Inc.");

		// And forwarded to its page debouncer: the three Nvidia edits are one pending burst.
		expect((await page("enwiki:39120").state()).pending).toEqual({
			head_rev_id: 1300000203,
			first_rev_id: 1300000201,
			revs_in_burst: 3,
		});

		// A replay of the whole stream (a crash before the cursor was saved) adds nothing to the debouncers.
		await runInDurableObject(stub, (_i, state) => {
			state.storage.sql.exec("DELETE FROM meta WHERE k = 'last_event_id'");
		});
		await evictDurableObject(stub);
		await stub.runSession();
		expect((await page("enwiki:39120").state()).pending?.revs_in_burst).toBe(3);
	});

	it("falls back to ?since= when the stream rejects the stored Last-Event-ID", async () => {
		const stub = tap("tap-reject");
		await stub.setPages(trackedPages);
		await runInDurableObject(stub, (_i, state) => {
			state.storage.sql.exec("INSERT OR REPLACE INTO meta (k, v) VALUES ('last_event_id', 'not json')");
			state.storage.sql.exec("INSERT OR REPLACE INTO meta (k, v) VALUES ('last_event_dt', '2026-12-21T10:05:00.000Z')");
		});
		await evictDurableObject(stub);
		expect(await stub.runSession()).toMatchObject({ ended: "http_error", frames: 0 });
		expect((await stub.status()).last_error).toBe("stream answered HTTP 400");
		await stub.runSession();
		const requests = await mockRequests();
		expect(requests[0]?.last_event_id).toBe("not json");
		expect(requests[1]?.last_event_id).toBeNull();
		expect(requests[1]?.query).toContain("since=2026-12-21T10%3A05%3A00.000Z");
	});

	it("keeps itself alive with alarms, and stop() ends the chain", async () => {
		const stub = tap("tap-alarm");
		await stub.setPages(trackedPages); // TAP_AUTOSTART is false in the tests
		expect((await stub.status()).next_alarm).toBeNull();
		await stub.ensureRunning();
		expect((await stub.status()).next_alarm).toBeNull(); // never started, autostart off
		const started = await stub.start();
		expect(started.running).toBe(true);
		expect(started.next_alarm).not.toBeNull();
		const stopped = await stub.stop();
		expect(stopped).toMatchObject({ running: false, next_alarm: null });
	});
});
