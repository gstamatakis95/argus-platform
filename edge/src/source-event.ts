/**
 * SourceEvent: what the edge files as a job (POST /internal/jobs), one per debounced burst of edits to one page.
 * The contract is contracts/source-event.schema.json (JSON Schema 2020-12); the core's fixture replayer emits the
 * same shape, so the mapper cannot tell the two apart. Change both together.
 */

export type SourceKind = "edit" | "new" | "delete" | "restore";

export interface TapEvent {
	schema_version: 1;
	source: "wikipedia" | "wikidata";
	/** Database name: `enwiki`, `wikidatawiki`. */
	wiki: string;
	/** null when the stream does not carry it (recentchange) and the tracked entry gave none. */
	page_id: number | null;
	title: string;
	namespace: number;
	/** null for a log event without a revision (recentchange delete/restore). */
	rev_id: number | null;
	parent_rev_id: number | null;
	/** RFC 3339, UTC. */
	rev_dt: string;
	/** Base-36 SHA-1 of the revision; null when the stream does not carry it (recentchange). */
	sha1: string | null;
	/** sha1 of the parent revision when the stream carries it (page_change prior_state); not part of the contract. */
	parent_sha1?: string | null;
	bot: boolean;
	/** Never an IP address: anonymous editors become "anonymous". */
	user: string;
	comment: string;
	kind: SourceKind;
	/** EventStreams `meta.id`. */
	event_id: string;
	raw: Record<string, unknown>;
}

export interface SourceEvent extends Omit<TapEvent, "parent_sha1"> {
	/** First revision of the debounced burst (equals rev_id for a burst of one). */
	first_rev_id: number | null;
	revs_in_burst: number;
}
