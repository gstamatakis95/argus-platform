import { DurableObject } from "cloudflare:workers";
import { type Env, intVar } from "../env.ts";
import { createLogger, type Logger } from "../log.ts";
import type { SourceEvent, TapEvent } from "../source-event.ts";

/**
 * PageDebouncer: one Durable Object per page, named `<wiki>:<page_id>` (or `<wiki>:title:<title>` when the stream
 * gives no page id; see events.ts pageKey).
 *
 * The first event of a burst stores itself as pending and sets an alarm DEBOUNCE_SECONDS later (default 900).
 * Later events of the burst replace the head and count up `revs_in_burst`; they do not move the alarm, so a page
 * that is edited non-stop still emits every DEBOUNCE_SECONDS. On the alarm:
 *
 *  - if the head is an edit whose sha1 equals the base sha1 (the parent of the burst's first revision when the
 *    stream carries it, else the last sha1 this page emitted), the burst undid itself (vandalism and its revert,
 *    or a self-revert): it is dropped and nothing is sent;
 *  - otherwise one message goes to the CHANGES queue: the head as a SourceEvent, with `first_rev_id`,
 *    `revs_in_burst`, and `parent_rev_id` set to the revision before the burst, so the consumer diffs
 *    parent_rev_id..rev_id once.
 *
 * Idempotent: an edit whose rev_id is not above the highest one seen, or an event_id seen recently, is ignored, so
 * a tap that replays after a crash adds nothing. If the send fails the alarm throws and the runtime retries it.
 */

interface Pending {
	head: TapEvent;
	first_rev_id: number | null;
	base_rev_id: number | null;
	base_sha1: string | null;
	revs: number;
	first_at: number;
}

export interface AddResult {
	status: "pending" | "duplicate";
	revs_in_burst: number;
	alarm_at: number | null;
}

export interface PageState {
	pending: { head_rev_id: number | null; first_rev_id: number | null; revs_in_burst: number } | null;
	last_emitted_sha1: string | null;
	last_emitted_rev_id: number | null;
	emitted: number;
	dropped: number;
	alarm_at: number | null;
}

const RECENT_EVENT_IDS = 64;
/** Queue messages are capped at 128 KB; past this the raw payload is replaced by a stub. */
const MAX_MESSAGE_BYTES = 120_000;

export class PageDebouncer extends DurableObject<Env> {
	private readonly log: Logger;

	constructor(ctx: DurableObjectState, env: Env) {
		super(ctx, env);
		this.log = createLogger({ component: "page" });
	}

	async add(event: TapEvent): Promise<AddResult> {
		const s = this.ctx.storage;
		const recent = (await s.get<string[]>("recent_event_ids")) ?? [];
		const maxRev = await s.get<number>("max_rev_id");
		const revisionKind = event.kind === "edit" || event.kind === "new";
		const stale = revisionKind && event.rev_id !== null && maxRev !== undefined && event.rev_id <= maxRev;
		let pending = await s.get<Pending>("pending");
		if (stale || recent.includes(event.event_id)) {
			return { status: "duplicate", revs_in_burst: pending?.revs ?? 0, alarm_at: await s.getAlarm() };
		}
		if (pending === undefined) {
			const lastSha1 = (await s.get<string>("last_emitted_sha1")) ?? null;
			pending = {
				head: event,
				first_rev_id: event.rev_id,
				base_rev_id: event.parent_rev_id,
				base_sha1: event.parent_sha1 ?? lastSha1,
				revs: 1,
				first_at: Date.now(),
			};
			await s.setAlarm(Date.now() + this.debounceMs());
		} else {
			pending.head = event;
			pending.revs += 1;
			if (pending.first_rev_id === null) pending.first_rev_id = event.rev_id;
			if (pending.base_rev_id === null) pending.base_rev_id = event.parent_rev_id;
		}
		await s.put({
			pending,
			recent_event_ids: [...recent, event.event_id].slice(-RECENT_EVENT_IDS),
			...(revisionKind && event.rev_id !== null ? { max_rev_id: Math.max(event.rev_id, maxRev ?? 0) } : {}),
		});
		return { status: "pending", revs_in_burst: pending.revs, alarm_at: await s.getAlarm() };
	}

	override async alarm(): Promise<void> {
		const s = this.ctx.storage;
		const pending = await s.get<Pending>("pending");
		if (pending === undefined) return;
		const head = pending.head;
		const revisionKind = head.kind === "edit" || head.kind === "new";
		if (revisionKind && head.sha1 !== null && pending.base_sha1 !== null && head.sha1 === pending.base_sha1) {
			await s.put("dropped", ((await s.get<number>("dropped")) ?? 0) + 1);
			await s.delete("pending");
			this.log.info("page.dropped_noop", { wiki: head.wiki, rev_id: head.rev_id, revs_in_burst: pending.revs });
			return;
		}
		const { parent_sha1: _parentSha1, ...rest } = head;
		const message: SourceEvent = {
			...rest,
			parent_rev_id: pending.base_rev_id ?? head.parent_rev_id,
			first_rev_id: pending.first_rev_id,
			revs_in_burst: pending.revs,
		};
		await this.publish(message);
		await s.put({
			emitted: ((await s.get<number>("emitted")) ?? 0) + 1,
			...(head.sha1 !== null ? { last_emitted_sha1: head.sha1 } : {}),
			...(head.rev_id !== null ? { last_emitted_rev_id: head.rev_id } : {}),
		});
		await s.delete("pending");
		this.log.info("page.emitted", {
			wiki: head.wiki,
			rev_id: head.rev_id,
			kind: head.kind,
			revs_in_burst: pending.revs,
		});
	}

	/** Sends one SourceEvent to CHANGES as `text` (JSON), the content type an HTTP pull consumer reads verbatim. */
	async publish(message: SourceEvent): Promise<void> {
		let body = JSON.stringify(message);
		if (new TextEncoder().encode(body).byteLength > MAX_MESSAGE_BYTES) {
			body = JSON.stringify({ ...message, raw: { truncated: true, event_id: message.event_id } });
		}
		await this.env.CHANGES.send(body, { contentType: "text" });
	}

	async state(): Promise<PageState> {
		const s = this.ctx.storage;
		const pending = await s.get<Pending>("pending");
		return {
			pending:
				pending === undefined
					? null
					: { head_rev_id: pending.head.rev_id, first_rev_id: pending.first_rev_id, revs_in_burst: pending.revs },
			last_emitted_sha1: (await s.get<string>("last_emitted_sha1")) ?? null,
			last_emitted_rev_id: (await s.get<number>("last_emitted_rev_id")) ?? null,
			emitted: (await s.get<number>("emitted")) ?? 0,
			dropped: (await s.get<number>("dropped")) ?? 0,
			alarm_at: await s.getAlarm(),
		};
	}

	private debounceMs(): number {
		return intVar(this.env.DEBOUNCE_SECONDS, 900, 0, 86_400) * 1000;
	}
}
