import type { SourceKind, TapEvent } from "../source-event.ts";

/**
 * EventStreams payloads to TapEvent, and the tap's filter.
 *
 * Two stream shapes are understood, chosen by the payload's `$schema`:
 *
 *  - `mediawiki.recentchange` (/mediawiki/recentchange/1.0.0): `type` edit/new/log, `namespace`, `title`,
 *    `revision {old,new}`, `timestamp` (seconds), `user`, `bot`, `log_type`/`log_action`. It carries **no page id
 *    and no sha1**: page_id comes from the tracked entry when one was given, sha1 is null.
 *  - `mediawiki.page_change.v1` (/mediawiki/page/change/1.x): `page.page_id`, `revision.rev_sha1`,
 *    `revision.rev_parent_id`, `prior_state.revision.rev_sha1`, `page_change_kind`. Everything SourceEvent needs.
 *
 * Every stream carries canary events (`meta.domain == "canary"`, about every 15 minutes, from argus-wiki
 * events.rs); they are counted and skipped. Revert tags are not in the stream; a revert shows up as a head sha1
 * equal to the base sha1, which the page debouncer drops.
 */

export type SkipReason = "invalid" | "canary" | "kind" | "namespace" | "untracked" | "bot";

export interface TrackedPage {
	wiki: string;
	title: string;
	page_id: number | null;
}

export type Lookup = (wiki: string, title: string, pageId: number | null) => TrackedPage | undefined;

export interface FilterOptions {
	includeBots: boolean;
	lookup: Lookup;
}

export type Decision = { accept: true; event: TapEvent } | { accept: false; reason: SkipReason };

type Json = Record<string, unknown>;

const IPV4 = /^(25[0-5]|2[0-4]\d|1?\d?\d)(\.(25[0-5]|2[0-4]\d|1?\d?\d)){3}$/;
const IPV6 = /^[0-9a-f:]+$/i;

/** True for an IPv4 or IPv6 address (how MediaWiki names logged-out editors without temporary accounts). */
export function isIpLike(user: string): boolean {
	const u = user.trim();
	if (IPV4.test(u)) return true;
	return u.includes(":") && u.split(":").length >= 3 && IPV6.test(u);
}

/** The user as SourceEvent carries it: empty stays empty, an IP becomes "anonymous". */
export function safeUser(user: unknown): string {
	if (typeof user !== "string") return "";
	return isIpLike(user) ? "anonymous" : user;
}

/** MediaWiki title normalisation for namespace 0: underscores to spaces, trimmed, first letter upper case. */
export function normalizeTitle(title: string): string {
	const t = title.replace(/_/g, " ").replace(/\s+/g, " ").trim();
	if (t === "") return t;
	const first = String.fromCodePoint(t.codePointAt(0) ?? 0);
	return first.toUpperCase() + t.slice(first.length);
}

export function sourceOf(wiki: string): "wikipedia" | "wikidata" {
	return wiki === "wikidatawiki" ? "wikidata" : "wikipedia";
}

function obj(v: unknown): Json | undefined {
	return v !== null && typeof v === "object" && !Array.isArray(v) ? (v as Json) : undefined;
}
function str(v: unknown): string | undefined {
	return typeof v === "string" ? v : undefined;
}
function int(v: unknown): number | null {
	return typeof v === "number" && Number.isInteger(v) ? v : null;
}

/** RFC 3339 UTC without milliseconds. */
export function isoSeconds(ms: number): string {
	return new Date(ms).toISOString().replace(/\.\d{3}Z$/, "Z");
}

interface Parsed {
	wiki: string;
	title: string;
	namespace: number;
	page_id: number | null;
	rev_id: number | null;
	parent_rev_id: number | null;
	rev_dt: string;
	sha1: string | null;
	parent_sha1: string | null;
	bot: boolean;
	user: string;
	comment: string;
	kind: SourceKind;
}

function recentChangeKind(e: Json): SourceKind | null {
	const type = str(e.type);
	if (type === "edit") return "edit";
	if (type === "new") return "new";
	if (type === "log" && str(e.log_type) === "delete") {
		const action = str(e.log_action);
		if (action === "delete") return "delete";
		if (action === "restore") return "restore";
	}
	return null;
}

function fromRecentChange(e: Json): Parsed | SkipReason {
	const wiki = str(e.wiki);
	const title = str(e.title);
	const namespace = int(e.namespace);
	if (!wiki || title === undefined || namespace === null) return "invalid";
	const kind = recentChangeKind(e);
	if (kind === null) return "kind";
	const revision = obj(e.revision);
	const ts = typeof e.timestamp === "number" ? e.timestamp * 1000 : Date.parse(str(obj(e.meta)?.dt) ?? "");
	if (!Number.isFinite(ts)) return "invalid";
	return {
		wiki,
		title,
		namespace,
		page_id: null,
		rev_id: int(revision?.new),
		parent_rev_id: int(revision?.old),
		rev_dt: isoSeconds(ts),
		sha1: null,
		parent_sha1: null,
		bot: e.bot === true,
		user: safeUser(e.user),
		comment: str(e.comment) ?? "",
		kind,
	};
}

const PAGE_CHANGE_KINDS: Record<string, SourceKind> = {
	create: "new",
	edit: "edit",
	delete: "delete",
	undelete: "restore",
};

function fromPageChange(e: Json): Parsed | SkipReason {
	const page = obj(e.page);
	const revision = obj(e.revision);
	const wiki = str(e.wiki_id);
	const title = str(page?.page_title);
	const namespace = int(page?.namespace_id);
	if (!wiki || !page || title === undefined || namespace === null) return "invalid";
	const kind = PAGE_CHANGE_KINDS[str(e.page_change_kind) ?? ""];
	if (kind === undefined) return "kind";
	const performer = obj(e.performer) ?? obj(revision?.editor);
	const dt = Date.parse(str(revision?.rev_dt) ?? str(e.dt) ?? "");
	if (!Number.isFinite(dt)) return "invalid";
	const prior = obj(obj(e.prior_state)?.revision);
	return {
		wiki,
		title,
		namespace,
		page_id: int(page.page_id),
		rev_id: int(revision?.rev_id),
		parent_rev_id: int(revision?.rev_parent_id),
		rev_dt: isoSeconds(dt),
		sha1: str(revision?.rev_sha1) ?? null,
		parent_sha1: str(prior?.rev_sha1) ?? null,
		bot: performer?.is_bot === true,
		user: safeUser(performer?.user_text),
		comment: str(revision?.comment) ?? "",
		kind,
	};
}

/** Decides whether a stream payload is kept, and maps it to a TapEvent if so. */
export function decide(payload: unknown, options: FilterOptions): Decision {
	const e = obj(payload);
	if (!e) return { accept: false, reason: "invalid" };
	const meta = obj(e.meta);
	if (str(meta?.domain) === "canary") return { accept: false, reason: "canary" };
	const schema = str(e.$schema) ?? "";
	const parsed = schema.startsWith("/mediawiki/page/change/") ? fromPageChange(e) : fromRecentChange(e);
	if (typeof parsed === "string") return { accept: false, reason: parsed };
	// Articles, and Wikidata item pages (Q-ids live in namespace 0 of wikidatawiki).
	if (parsed.namespace !== 0) return { accept: false, reason: "namespace" };
	const title = normalizeTitle(parsed.title);
	const tracked = options.lookup(parsed.wiki, title, parsed.page_id);
	if (tracked === undefined) return { accept: false, reason: "untracked" };
	if (parsed.bot && !options.includeBots) return { accept: false, reason: "bot" };
	return {
		accept: true,
		event: {
			schema_version: 1,
			source: sourceOf(parsed.wiki),
			...parsed,
			title,
			page_id: parsed.page_id ?? tracked.page_id,
			event_id: str(meta?.id) ?? `${parsed.wiki}:${parsed.rev_id ?? "log"}:${parsed.rev_dt}`,
			raw: e,
		},
	};
}

/** R2 key of an accepted raw event: `raw/<wiki>/<yyyy>/<mm>/<dd>/<hh>/<rev_id>.json` (UTC of rev_dt). */
export function archiveKey(event: TapEvent): string {
	const d = new Date(event.rev_dt);
	const p = (n: number) => String(n).padStart(2, "0");
	const leaf = event.rev_id !== null ? String(event.rev_id) : `${event.kind}-${event.event_id}`;
	return `raw/${event.wiki}/${d.getUTCFullYear()}/${p(d.getUTCMonth() + 1)}/${p(d.getUTCDate())}/${p(d.getUTCHours())}/${leaf}.json`;
}

/** Name of the page debouncer of an event: `<wiki>:<page_id>`, or `<wiki>:title:<title>` without a page id. */
export function pageKey(event: Pick<TapEvent, "wiki" | "page_id" | "title">): string {
	return event.page_id !== null ? `${event.wiki}:${event.page_id}` : `${event.wiki}:title:${event.title}`;
}

/** Parses one tracked entry from PUT /internal/tap/pages: `{wiki, title, page_id?}` or a bare Q-id string. */
export function parseTrackedEntry(entry: unknown): TrackedPage | null {
	if (typeof entry === "string") {
		return /^Q[1-9]\d*$/.test(entry) ? { wiki: "wikidatawiki", title: entry, page_id: null } : null;
	}
	const e = obj(entry);
	if (!e) return null;
	const wiki = str(e.wiki);
	const title = str(e.title);
	if (!wiki || !/^[a-z][a-z0-9_]{1,40}wiki$/.test(wiki) || !title || title.length > 255) return null;
	const pageId = e.page_id === undefined || e.page_id === null ? null : int(e.page_id);
	if (e.page_id !== undefined && e.page_id !== null && (pageId === null || pageId <= 0)) return null;
	const normalized = normalizeTitle(title);
	if (normalized === "") return null;
	return { wiki, title: normalized, page_id: pageId };
}
