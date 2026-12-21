import { DurableObject } from "cloudflare:workers";
import { boolVar, type Env, intVar, isLocal } from "../env.ts";
import { createLogger, errorFields, type Logger } from "../log.ts";
import { archiveKey, decide, pageKey, parseTrackedEntry, type TrackedPage } from "./events.ts";
import { type SseFrame, SseParser } from "./sse.ts";

/**
 * WikiTap: the one Durable Object (name "tap") that holds the EventStreams connection.
 *
 * Lifecycle. An alarm runs one *session*: one streaming fetch, read until the server closes it, it fails, or
 * TAP_SESSION_SECONDS pass (an outbound connection keeps a DO alive for at most 15 minutes per operation). When the
 * session ends the alarm sets the next one: 1 s after a session that received events, else after an exponential
 * backoff with full jitter (1 s to 60 s, as argus-wiki's stream.rs). A watchdog alarm is set before every session,
 * so a crashed isolate also reconnects. The cron trigger calls ensureRunning() as a last resort.
 *
 * Resume. The SSE `id` of EventStreams is a JSON array of per-partition offsets
 * (`[{"topic":"eqiad.mediawiki.recentchange","partition":0,"offset":…},…]`). It is stored as an opaque string and
 * sent back as `Last-Event-ID`. It is saved only after an accepted event is in R2 and in its page debouncer, so a
 * crash replays a few events, which the debouncers ignore by rev_id. A 4xx on a stored id (expired offsets) drops
 * it and resumes with `?since=<last event time>`.
 *
 * Filter. Only tracked pages: (wiki, title) pairs, optionally with page_id, and Wikidata Q-ids
 * (`wikidatawiki`, title `Q…`), kept in this object's SQLite and replaced by setPages(). Namespace 0 only; edit,
 * new, delete and restore; bots skipped unless TAP_INCLUDE_BOTS; canary events skipped.
 */

const BACKOFF_MIN_MS = 1_000;
const BACKOFF_MAX_MS = 60_000;
const CURSOR_EVERY_EVENTS = 100;
const CURSOR_EVERY_MS = 5_000;
const IDLE_RECHECK_MS = 300_000;
const MAX_TRACKED = 50_000;

export interface SessionResult {
	progressed: boolean;
	frames: number;
	accepted: number;
	ended: "eof" | "deadline" | "error" | "http_error" | "stopped" | "idle";
}

export type SetPagesResult =
	{ ok: true; tracked: number; wikipedia: number; wikidata: number } | { ok: false; error: string };

export interface TapStatus {
	running: boolean;
	connected: boolean;
	stream_url: string;
	last_event_id: string | null;
	last_event_dt: string | null;
	last_event_at: string | null;
	/** Seconds between the last event's `meta.dt` and when the tap received it. */
	lag_seconds: number | null;
	seconds_since_last_event: number | null;
	tracked: { total: number; wikipedia: number; wikidata: number };
	counts: Record<string, number>;
	sessions: number;
	last_error: string | null;
	next_alarm: string | null;
}

export class WikiTap extends DurableObject<Env> {
	private readonly sql: SqlStorage;
	private readonly log: Logger;
	private byTitle = new Map<string, TrackedPage>();
	private byPageId = new Map<string, TrackedPage>();
	private connected = false;
	private abort: AbortController | null = null;
	private counts: Record<string, number>;
	private lastEventId: string | null;
	private lastEventDt: string | null;
	private lastEventAt: number | null;
	private sinceFlush = 0;
	private lastFlush = 0;

	constructor(ctx: DurableObjectState, env: Env) {
		super(ctx, env);
		this.sql = ctx.storage.sql;
		this.log = createLogger({ component: "tap" });
		this.sql.exec(
			"CREATE TABLE IF NOT EXISTS tracked (wiki TEXT NOT NULL, title TEXT NOT NULL, page_id INTEGER, PRIMARY KEY (wiki, title))",
		);
		this.sql.exec("CREATE TABLE IF NOT EXISTS meta (k TEXT PRIMARY KEY, v TEXT NOT NULL)");
		this.loadTracked();
		this.counts = JSON.parse(this.meta("counts") ?? "{}") as Record<string, number>;
		this.lastEventId = this.meta("last_event_id");
		this.lastEventDt = this.meta("last_event_dt");
		const at = this.meta("last_event_at");
		this.lastEventAt = at === null ? null : Number(at);
	}

	// ---- RPC API (called by the Worker's /internal/tap routes and the cron) ----

	/** Replaces the tracked set. Entries: `{wiki, title, page_id?}` or a bare Wikidata Q-id string. */
	async setPages(entries: unknown): Promise<SetPagesResult> {
		if (!Array.isArray(entries)) return { ok: false, error: "body must be a JSON list of pages" };
		if (entries.length > MAX_TRACKED) return { ok: false, error: `at most ${MAX_TRACKED} pages` };
		const parsed: TrackedPage[] = [];
		for (const [i, entry] of entries.entries()) {
			const page = parseTrackedEntry(entry);
			if (page === null) return { ok: false, error: `entry ${i}: expected {wiki, title, page_id?} or a Q-id string` };
			parsed.push(page);
		}
		this.ctx.storage.transactionSync(() => {
			this.sql.exec("DELETE FROM tracked");
			for (const p of parsed) {
				this.sql.exec(
					"INSERT OR REPLACE INTO tracked (wiki, title, page_id) VALUES (?, ?, ?)",
					p.wiki,
					p.title,
					p.page_id,
				);
			}
		});
		this.loadTracked();
		if (boolVar(this.env.TAP_AUTOSTART, true) && this.byTitle.size > 0) await this.ensureRunning();
		return { ok: true, tracked: this.byTitle.size, ...this.trackedSplit() };
	}

	async pages(): Promise<TrackedPage[]> {
		return [...this.byTitle.values()];
	}

	async status(): Promise<TapStatus> {
		const alarm = await this.ctx.storage.getAlarm();
		const lagMs =
			this.lastEventDt !== null && this.lastEventAt !== null ? this.lastEventAt - Date.parse(this.lastEventDt) : null;
		return {
			running: this.meta("stopped") !== "1",
			connected: this.connected,
			stream_url: this.streamUrl(),
			last_event_id: this.lastEventId,
			last_event_dt: this.lastEventDt,
			last_event_at: this.lastEventAt === null ? null : new Date(this.lastEventAt).toISOString(),
			lag_seconds: lagMs === null || Number.isNaN(lagMs) ? null : Math.round(lagMs / 100) / 10,
			seconds_since_last_event: this.lastEventAt === null ? null : Math.round((Date.now() - this.lastEventAt) / 1000),
			tracked: { total: this.byTitle.size, ...this.trackedSplit() },
			counts: { ...this.counts },
			sessions: Number(this.meta("sessions") ?? "0"),
			last_error: this.meta("last_error"),
			next_alarm: alarm === null ? null : new Date(alarm).toISOString(),
		};
	}

	async start(): Promise<TapStatus> {
		this.setMeta("stopped", "0");
		await this.ctx.storage.setAlarm(Date.now());
		return this.status();
	}

	async stop(): Promise<TapStatus> {
		this.setMeta("stopped", "1");
		this.abort?.abort("stopped");
		await this.ctx.storage.deleteAlarm();
		return this.status();
	}

	/** Sets an alarm now unless one is pending, the tap was stopped, or autostart is off and it never started. */
	async ensureRunning(): Promise<void> {
		const stopped = this.meta("stopped");
		if (stopped === "1") return;
		if (stopped === null && !boolVar(this.env.TAP_AUTOSTART, true)) return;
		if ((await this.ctx.storage.getAlarm()) === null) await this.ctx.storage.setAlarm(Date.now());
	}

	// ---- Alarm: one session, then the next alarm ----

	override async alarm(): Promise<void> {
		if (this.meta("stopped") === "1") return;
		const sessionMs = this.sessionMs();
		await this.ctx.storage.setAlarm(Date.now() + sessionMs + 30_000);
		if (this.connected) return;
		const result = await this.runSession();
		if (this.meta("stopped") === "1") return;
		let delay: number;
		if (result.ended === "idle") delay = IDLE_RECHECK_MS;
		else if (result.progressed) {
			this.setMeta("backoff_ms", String(BACKOFF_MIN_MS));
			delay = BACKOFF_MIN_MS;
		} else delay = this.nextBackoff();
		await this.ctx.storage.setAlarm(Date.now() + delay);
	}

	/** One streaming connection, read to its end. Public so tests can drive sessions one by one. */
	async runSession(): Promise<SessionResult> {
		const result: SessionResult = { progressed: false, frames: 0, accepted: 0, ended: "eof" };
		if (this.byTitle.size === 0) return { ...result, ended: "idle" };
		const ua = this.userAgent();
		if (ua === null) {
			this.setMeta("last_error", "WIKI_CONTACT is not set; Wikimedia requires a contact in the User-Agent");
			return { ...result, ended: "error" };
		}
		const url = new URL(this.streamUrl());
		const headers = new Headers({ accept: "text/event-stream", "user-agent": ua });
		const lastId = this.lastEventId;
		if (lastId !== null) headers.set("last-event-id", lastId);
		else {
			const since = this.meta("resume_since");
			if (since !== null) url.searchParams.set("since", since);
		}
		const abort = new AbortController();
		this.abort = abort;
		const timer = setTimeout(() => abort.abort("deadline"), this.sessionMs());
		this.connected = true;
		this.bump("sessions_started");
		try {
			const res = await fetch(url.toString(), { headers, signal: abort.signal });
			if (!res.ok || res.body === null) {
				await res.body?.cancel();
				this.onHttpError(res.status, lastId);
				return { ...result, ended: "http_error" };
			}
			this.log.info("tap.connected", { status: res.status, resumed: lastId !== null });
			const parser = new SseParser();
			const reader = res.body.getReader();
			for (;;) {
				const { done, value } = await reader.read();
				if (done) break;
				for (const frame of parser.feed(value)) {
					result.frames += 1;
					result.progressed = true;
					if (await this.onFrame(frame)) result.accepted += 1;
				}
			}
			this.setMeta("last_error", null);
		} catch (error) {
			const reason = abort.signal.aborted ? String(abort.signal.reason) : "error";
			result.ended = reason === "deadline" ? "deadline" : reason === "stopped" ? "stopped" : "error";
			if (result.ended === "error") {
				this.log.warn("tap.disconnected", errorFields(error));
				this.setMeta("last_error", error instanceof Error ? error.message.slice(0, 300) : "stream error");
			}
		} finally {
			clearTimeout(timer);
			this.connected = false;
			this.abort = null;
			this.flushCursor(true);
			this.setMeta("sessions", String(Number(this.meta("sessions") ?? "0") + 1));
			this.log.info("tap.session_end", { ended: result.ended, frames: result.frames, accepted: result.accepted });
		}
		return result;
	}

	// ---- internals ----

	/** Handles one SSE frame; true when the event was accepted. Throws (ending the session) if R2 or a page fails. */
	private async onFrame(frame: SseFrame): Promise<boolean> {
		this.bump("seen");
		if (frame.id !== null) this.lastEventId = frame.id;
		this.lastEventAt = Date.now();
		let payload: unknown;
		try {
			payload = JSON.parse(frame.data);
		} catch {
			this.bump("invalid");
			this.flushCursor(false);
			return false;
		}
		const dt = (payload as { meta?: { dt?: unknown } } | null)?.meta?.dt;
		if (typeof dt === "string") this.lastEventDt = dt;
		const decision = decide(payload, {
			includeBots: boolVar(this.env.TAP_INCLUDE_BOTS, false),
			lookup: (wiki, title, pageId) =>
				(pageId !== null ? this.byPageId.get(`${wiki}|${pageId}`) : undefined) ?? this.byTitle.get(`${wiki}|${title}`),
		});
		if (!decision.accept) {
			this.bump(`skipped_${decision.reason}`);
			this.flushCursor(false);
			return false;
		}
		const event = decision.event;
		await this.env.RAW.put(archiveKey(event), JSON.stringify(event.raw), {
			httpMetadata: { contentType: "application/json" },
			customMetadata: { event_id: event.event_id, kind: event.kind },
		});
		const page = this.env.PAGE.get(this.env.PAGE.idFromName(pageKey(event)));
		await page.add(event);
		this.bump("accepted");
		this.flushCursor(true);
		return true;
	}

	private onHttpError(status: number, lastId: string | null): void {
		this.bump("http_errors");
		if (status >= 400 && status < 500 && lastId !== null) {
			// A stale or malformed offset list: fall back to a time-based resume, as argus-wiki does.
			this.lastEventId = null;
			this.setMeta("last_event_id", null);
			if (this.lastEventDt !== null) this.setMeta("resume_since", this.lastEventDt);
			this.log.warn("tap.last_event_id_rejected", { status });
		}
		this.setMeta("last_error", `stream answered HTTP ${status}`);
	}

	private flushCursor(force: boolean): void {
		this.sinceFlush += 1;
		const now = Date.now();
		if (!force && this.sinceFlush < CURSOR_EVERY_EVENTS && now - this.lastFlush < CURSOR_EVERY_MS) return;
		this.ctx.storage.transactionSync(() => {
			this.setMeta("last_event_id", this.lastEventId);
			this.setMeta("last_event_dt", this.lastEventDt);
			this.setMeta("last_event_at", this.lastEventAt === null ? null : String(this.lastEventAt));
			this.setMeta("counts", JSON.stringify(this.counts));
			if (this.lastEventId !== null) this.setMeta("resume_since", null);
		});
		this.sinceFlush = 0;
		this.lastFlush = now;
	}

	private nextBackoff(): number {
		const prev = Number(this.meta("backoff_ms") ?? String(BACKOFF_MIN_MS));
		const ceiling = Math.min(BACKOFF_MAX_MS, Math.max(BACKOFF_MIN_MS, prev * 2));
		this.setMeta("backoff_ms", String(ceiling));
		return BACKOFF_MIN_MS + Math.floor(Math.random() * (ceiling - BACKOFF_MIN_MS + 1));
	}

	private streamUrl(): string {
		return this.env.WIKI_STREAM_URL ?? "https://stream.wikimedia.org/v2/stream/recentchange";
	}

	private sessionMs(): number {
		return intVar(this.env.TAP_SESSION_SECONDS, 840, 1, 870) * 1000;
	}

	/** WIKI_USER_AGENT plus the WIKI_CONTACT secret; null outside env local when no contact is set. */
	private userAgent(): string | null {
		const base = this.env.WIKI_USER_AGENT?.trim() || "ArgusEdge/0.1";
		const contact = this.env.WIKI_CONTACT?.trim();
		if (contact) return `${base} ${contact}`;
		return isLocal(this.env) ? base : null;
	}

	private loadTracked(): void {
		const byTitle = new Map<string, TrackedPage>();
		const byPageId = new Map<string, TrackedPage>();
		for (const row of this.sql.exec<{ wiki: string; title: string; page_id: number | null }>(
			"SELECT wiki, title, page_id FROM tracked",
		)) {
			const page = { wiki: row.wiki, title: row.title, page_id: row.page_id };
			byTitle.set(`${row.wiki}|${row.title}`, page);
			if (row.page_id !== null) byPageId.set(`${row.wiki}|${row.page_id}`, page);
		}
		this.byTitle = byTitle;
		this.byPageId = byPageId;
	}

	private trackedSplit(): { wikipedia: number; wikidata: number } {
		let wikidata = 0;
		for (const p of this.byTitle.values()) if (p.wiki === "wikidatawiki") wikidata += 1;
		return { wikipedia: this.byTitle.size - wikidata, wikidata };
	}

	private bump(name: string): void {
		this.counts[name] = (this.counts[name] ?? 0) + 1;
	}

	private meta(k: string): string | null {
		const row = this.sql.exec<{ v: string }>("SELECT v FROM meta WHERE k = ?", k).toArray()[0];
		return row?.v ?? null;
	}

	private setMeta(k: string, v: string | null): void {
		if (v === null) this.sql.exec("DELETE FROM meta WHERE k = ?", k);
		else this.sql.exec("INSERT OR REPLACE INTO meta (k, v) VALUES (?, ?)", k, v);
	}
}
