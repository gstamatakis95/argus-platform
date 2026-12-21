import { runDurableObjectAlarm, runInDurableObject } from "cloudflare:test";
import { env } from "cloudflare:workers";
import { describe, expect, it, vi } from "vitest";
import type { SourceEvent, TapEvent } from "../src/source-event.ts";
import { decide, type Lookup, parseTrackedEntry } from "../src/tap/events.ts";
import type { PageDebouncer } from "../src/tap/page.ts";
import { pageChanges, trackedPages } from "./helpers.ts";
import { validate } from "./schema.ts";

const tracked = new Map(
	trackedPages.flatMap((e) => {
		const p = parseTrackedEntry(e);
		return p === null ? [] : [[`${p.wiki}|${p.title}`, p] as const];
	}),
);
const lookup: Lookup = (wiki, title) => tracked.get(`${wiki}|${title}`);

/** The page_change fixture's accepted events (they carry sha1), by rev_id. */
const events = new Map<number, TapEvent>();
for (const p of pageChanges) {
	const d = decide(p, { includeBots: false, lookup });
	if (d.accept && d.event.rev_id !== null) events.set(d.event.rev_id, d.event);
}
function ev(rev: number): TapEvent {
	const e = events.get(rev);
	if (e === undefined) throw new Error(`no fixture event for rev ${rev}`);
	return e;
}

/** A fresh debouncer whose queue sends are captured. */
async function debouncer(name: string): Promise<{ stub: DurableObjectStub<PageDebouncer>; sent: SourceEvent[] }> {
	const stub = env.PAGE.get(env.PAGE.idFromName(`${name}:${crypto.randomUUID()}`));
	const sent: SourceEvent[] = [];
	await runInDurableObject(stub, (instance: PageDebouncer) => {
		vi.spyOn(instance, "publish").mockImplementation(async (m: SourceEvent) => {
			sent.push(m);
		});
	});
	return { stub, sent };
}

describe("page debouncer", () => {
	it("coalesces a burst into one message, with the alarm set by the first event", async () => {
		const { stub, sent } = await debouncer("burst");
		const before = Date.now();
		const r1 = await stub.add(ev(1300000201));
		expect(r1.status).toBe("pending");
		expect(r1.alarm_at).toBeGreaterThanOrEqual(before + 900_000);
		const r2 = await stub.add(ev(1300000202));
		const r3 = await stub.add(ev(1300000203));
		expect(r3).toMatchObject({ status: "pending", revs_in_burst: 3 });
		expect(r2.alarm_at).toBe(r1.alarm_at);
		expect(r3.alarm_at).toBe(r1.alarm_at);
		expect(sent).toHaveLength(0);

		expect(await runDurableObjectAlarm(stub)).toBe(true);
		expect(sent).toHaveLength(1);
		const m = sent[0] as SourceEvent;
		expect(m).toMatchObject({
			wiki: "enwiki",
			page_id: 39120,
			title: "Nvidia",
			rev_id: 1300000203,
			first_rev_id: 1300000201,
			parent_rev_id: 1299996000,
			revs_in_burst: 3,
			kind: "edit",
		});
		expect("parent_sha1" in m).toBe(false);
		expect(validate(m)).toEqual([]);
		const state = await stub.state();
		expect(state).toMatchObject({ pending: null, emitted: 1, last_emitted_rev_id: 1300000203, alarm_at: null });
		expect(state.last_emitted_sha1).toBe(ev(1300000203).sha1);
	});

	it("drops a burst whose head sha1 equals the base (vandalism and its revert)", async () => {
		const { stub, sent } = await debouncer("revert");
		await stub.add(ev(1300000205)); // IP vandalism
		await stub.add(ev(1300000206)); // revert to the previous content
		await runDurableObjectAlarm(stub);
		expect(sent).toHaveLength(0);
		expect(await stub.state()).toMatchObject({ dropped: 1, emitted: 0, pending: null });

		// The next real edit starts a new burst and is sent.
		await stub.add(ev(1300000401));
		await runDurableObjectAlarm(stub);
		expect(sent.map((m) => [m.rev_id, m.first_rev_id, m.revs_in_burst])).toEqual([[1300000401, 1300000401, 1]]);
	});

	it("drops a no-op against the last emitted sha1 when the stream gives no parent sha1", async () => {
		const { stub, sent } = await debouncer("noop");
		const first = { ...ev(1300000101), parent_sha1: null };
		await stub.add(first);
		await runDurableObjectAlarm(stub);
		const sameContent = { ...ev(1300000302), sha1: first.sha1, parent_sha1: null, event_id: "e-noop" };
		await stub.add(sameContent);
		await runDurableObjectAlarm(stub);
		expect(sent.map((m) => m.rev_id)).toEqual([1300000101]);
		expect((await stub.state()).dropped).toBe(1);
	});

	it("ignores replayed events, and always sends deletions", async () => {
		const { stub, sent } = await debouncer("replay");
		await stub.add(ev(1300000201));
		expect((await stub.add(ev(1300000201))).status).toBe("duplicate");
		await runDurableObjectAlarm(stub);
		expect((await stub.add(ev(1300000201))).status).toBe("duplicate");
		const del = { ...ev(1290000001), kind: "delete" as const };
		await stub.add(del);
		await runDurableObjectAlarm(stub);
		expect(sent.map((m) => m.kind)).toEqual(["edit", "delete"]);
		expect(validate(sent[1])).toEqual([]);
	});

	it("keeps the burst when the send fails, so the alarm retry sends it", async () => {
		const stub = env.PAGE.get(env.PAGE.idFromName(`fail:${crypto.randomUUID()}`));
		await runInDurableObject(stub, (instance: PageDebouncer) => {
			vi.spyOn(instance, "publish").mockRejectedValueOnce(new Error("queue down"));
		});
		await stub.add(ev(1300000201));
		await runInDurableObject(stub, async (instance: PageDebouncer) => {
			await expect(instance.alarm()).rejects.toThrow("queue down");
		});
		expect((await stub.state()).pending?.revs_in_burst).toBe(1);
	});

	it("puts the message on CHANGES as text JSON, which the local consumer buffers for pull", async () => {
		const stub = env.PAGE.get(env.PAGE.idFromName(`e2e:${crypto.randomUUID()}`));
		await stub.add({ ...ev(2400000003), event_id: `e2e-${crypto.randomUUID()}` });
		await runDurableObjectAlarm(stub);
		const buffer = env.BUFFER?.get(env.BUFFER.idFromName("changes"));
		expect(buffer).toBeDefined();
		if (buffer === undefined) return;
		let found: SourceEvent | undefined;
		for (let i = 0; i < 50 && found === undefined; i++) {
			const pulled = await buffer.pull({ batch_size: 100, visibility_timeout_ms: 1 });
			for (const m of pulled.result?.messages ?? []) {
				const body = JSON.parse(m.body) as SourceEvent;
				if (body.rev_id === 2400000003) found = body;
			}
			if (found === undefined) await new Promise((r) => setTimeout(r, 100));
		}
		expect(found).toMatchObject({ source: "wikidata", title: "Q182477", revs_in_burst: 1 });
		expect(validate(found)).toEqual([]);
	});
});
