/**
 * Structured JSON logs, one object per line (Workers Logs and Logpush index the fields). Adapted from argus
 * apps/gateway/src/log.ts.
 *
 * A line holds event names, timings, sizes, paths and non-PII ids (`request_id`, `trace_id`). Never IP addresses,
 * emails, tokens, secrets or headers: callers must not pass them.
 */

export type LogFields = Record<string, string | number | boolean | null | undefined>;
type Level = "debug" | "info" | "warn" | "error";

export interface Logger {
	debug(event: string, fields?: LogFields): void;
	info(event: string, fields?: LogFields): void;
	warn(event: string, fields?: LogFields): void;
	error(event: string, fields?: LogFields): void;
	/** A logger that adds `fields` to every line. */
	with(fields: LogFields): Logger;
}

export function createLogger(base: LogFields = {}): Logger {
	const emit = (level: Level, event: string, fields?: LogFields) => {
		const text = JSON.stringify({ level, event, service: "argus-edge", ...base, ...fields });
		if (level === "error") console.error(text);
		else if (level === "warn") console.warn(text);
		else console.log(text);
	};
	return {
		debug: (event, fields) => emit("debug", event, fields),
		info: (event, fields) => emit("info", event, fields),
		warn: (event, fields) => emit("warn", event, fields),
		error: (event, fields) => emit("error", event, fields),
		with: (fields) => createLogger({ ...base, ...fields }),
	};
}

/** Error fields that are safe to log: the class and message of our own errors, the class only otherwise. */
export function errorFields(error: unknown): LogFields {
	if (error instanceof Error) return { error_type: error.name, error_message: error.message.slice(0, 300) };
	return { error_type: typeof error };
}
