import { describe, expect, it } from "vitest";
import type { SourceEvent, TapEvent } from "../src/source-event.ts";
import {
	archiveKey,
	decide,
	isIpLike,
	type Lookup,
	normalizeTitle,
	pageKey,
	parseTrackedEntry,
	safeUser,
	type TrackedPage,
} from "../src/tap/events.ts";
import { SseParser } from "../src/tap/sse.ts";
import { pageChanges, recentChanges, trackedPages } from "./helpers.ts";
import { validate } from "./schema.ts";

function lookupOf(entries: unknown[]): Lookup {
	const byTitle = new Map<string, TrackedPage>();
	const byId = new Map<string, TrackedPage>();
	for (const e of entries) {
		const p = parseTrackedEntry(e);
		if (p === null) throw new Error(`bad entry ${JSON.stringify(e)}`);
		byTitle.set(`${p.wiki}|${p.title}`, p);
		if (p.page_id !== null) byId.set(`${p.wiki}|${p.page_id}`, p);
	}
	return (wiki, title, pageId) =>
		(pageId !== null ? byId.get(`${wiki}|${pageId}`) : undefined) ?? byTitle.get(`${wiki}|${title}`);
}

const lookup = lookupOf(trackedPages);

function asMessage(e: TapEvent): SourceEvent {
	const { parent_sha1: _p, ...rest } = e;
	return { ...rest, first_rev_id: e.rev_id, revs_in_burst: 1 };
}

describe("tap filter on the recentchange fixture", () => {
	const decisions = recentChanges.map((p) => decide(p, { includeBots: false, lookup }));
	const accepted = decisions.flatMap((d) => (d.accept ? [d.event] : []));

	it("keeps only tracked namespace-0 edits, creations and deletions by people", () => {
		expect(accepted.map((e) => [e.wiki, e.title, e.kind, e.rev_id])).toEqual([
			["enwiki", "Apple Inc.", "edit", 1300000101],
			["wikidatawiki", "Q312", "edit", 2400000001],
			["enwiki", "Nvidia", "edit", 1300000201],
			["enwiki", "Nvidia", "edit", 1300000202],
			["enwiki", "Microsoft", "edit", 1300000205],
			["enwiki", "Nvidia", "edit", 1300000203],
			["enwiki", "Microsoft", "edit", 1300000206],
			["wikidatawiki", "Q182477", "edit", 2400000003],
			["enwiki", "Apple Inc. litigation", "delete", null],
			["enwiki", "Nvidia Rubin", "new", 1300000301],
			["enwiki", "Apple Inc.", "edit", 1300000302],
			["enwiki", "Microsoft", "edit", 1300000401],
			["wikidatawiki", "Q312", "edit", 2400000006],
		]);
	});

	it("counts every skip reason", () => {
		const reasons: Record<string, number> = {};
		for (const d of decisions) if (!d.accept) reasons[d.reason] = (reasons[d.reason] ?? 0) + 1;
		expect(reasons).toEqual({ canary: 2, untracked: 7, bot: 2, namespace: 4, kind: 2 });
	});

	it("keeps bot edits when configured", () => {
		const withBots = recentChanges.filter((p) => {
			const d = decide(p, { includeBots: true, lookup });
			return d.accept && d.event.bot;
		});
		expect(withBots).toHaveLength(2);
	});

	it("takes page ids from the tracked set, has no sha1, and hides IP editors", () => {
		const msAnon = accepted.find((e) => e.rev_id === 1300000205);
		expect(msAnon).toMatchObject({ page_id: 19001, sha1: null, user: "anonymous", parent_rev_id: 1300000103 });
		expect(accepted.find((e) => e.rev_id === 1300000302)?.user).toBe("anonymous"); // IPv6
		expect(accepted.find((e) => e.title === "Nvidia Rubin")?.page_id).toBeNull();
		expect(accepted.find((e) => e.title === "Q312")).toMatchObject({ source: "wikidata", page_id: null });
		expect(accepted[0]?.rev_dt).toBe("2026-12-21T10:00:17Z");
	});

	it("produces messages that satisfy contracts/source-event.schema.json", () => {
		for (const e of accepted) expect(validate(asMessage(e))).toEqual([]);
	});
});

describe("tap filter on the page_change fixture", () => {
	const accepted = pageChanges.flatMap((p) => {
		const d = decide(p, { includeBots: false, lookup });
		return d.accept ? [d.event] : [];
	});

	it("carries page id, sha1 and the parent's sha1", () => {
		const revert = accepted.find((e) => e.rev_id === 1300000206);
		const vandal = accepted.find((e) => e.rev_id === 1300000205);
		expect(revert?.page_id).toBe(19001);
		expect(revert?.sha1).toMatch(/^[0-9a-z]{31}$/);
		expect(vandal?.parent_sha1).toBe(revert?.sha1); // the revert restores the state before the vandalism
		expect(accepted.find((e) => e.kind === "delete")?.rev_id).toBe(1290000001);
		expect(accepted.find((e) => e.kind === "new")?.page_id).toBe(81234567);
		for (const e of accepted) expect(validate(asMessage(e))).toEqual([]);
	});
});

describe("schema", () => {
	it("rejects what the contract forbids", () => {
		const good = asMessage((decide(recentChanges[1], { includeBots: false, lookup }) as { event: TapEvent }).event);
		expect(validate(good)).toEqual([]);
		expect(validate({ ...good, user: "203.0.113.7" })).not.toEqual([]);
		expect(validate({ ...good, user: "2001:db8::1" })).not.toEqual([]);
		expect(validate({ ...good, kind: "move" })).not.toEqual([]);
		expect(validate({ ...good, rev_dt: "21 Dec 2026" })).not.toEqual([]);
		expect(validate({ ...good, extra: 1 })).not.toEqual([]);
		const { revs_in_burst: _r, ...missing } = good;
		expect(validate(missing)).not.toEqual([]);
	});
});

describe("helpers", () => {
	it("recognises IP addresses but not user names", () => {
		expect(isIpLike("203.0.113.7")).toBe(true);
		expect(isIpLike("2001:db8::7334")).toBe(true);
		expect(isIpLike("Wikiwriter42")).toBe(false);
		expect(isIpLike("~2025-31337-42")).toBe(false);
		expect(isIpLike("Talk:Foo:Bar")).toBe(false);
		expect(safeUser(undefined)).toBe("");
	});

	it("normalises titles, names R2 keys and page objects", () => {
		expect(normalizeTitle("apple_Inc.")).toBe("Apple Inc.");
		const e = { wiki: "enwiki", page_id: 856, title: "Apple Inc.", rev_id: 5, rev_dt: "2026-12-21T09:05:00Z" };
		expect(archiveKey({ ...e, kind: "edit", event_id: "x" } as TapEvent)).toBe("raw/enwiki/2026/12/21/09/5.json");
		expect(pageKey(e)).toBe("enwiki:856");
		expect(pageKey({ ...e, page_id: null })).toBe("enwiki:title:Apple Inc.");
		expect(parseTrackedEntry("Q312")).toEqual({ wiki: "wikidatawiki", title: "Q312", page_id: null });
		expect(parseTrackedEntry("312")).toBeNull();
		expect(parseTrackedEntry({ wiki: "enwiki", title: "X", page_id: -1 })).toBeNull();
	});
});

describe("SSE parser", () => {
	it("handles ids, comments, CRLF and chunk boundaries inside multi-byte characters", () => {
		const text =
			':ok\n\nevent: message\nid: [{"topic":"t","offset":1}]\ndata: {"a":"Καλημέρα"}\n\nid: 2\r\ndata: x\r\ndata: y\r\n\r\n';
		const bytes = new TextEncoder().encode(text);
		const whole = new SseParser().feed(bytes);
		expect(whole).toEqual([
			{ event: "message", id: '[{"topic":"t","offset":1}]', data: '{"a":"Καλημέρα"}' },
			{ event: "message", id: "2", data: "x\ny" },
		]);
		const p = new SseParser();
		const frames = [];
		for (let i = 0; i < bytes.length; i++) frames.push(...p.feed(bytes.subarray(i, i + 1)));
		expect(frames).toEqual(whole);
		expect(p.lastId).toBe("2");
	});
});
