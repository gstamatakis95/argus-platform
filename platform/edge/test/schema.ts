/**
 * A small JSON Schema (2020-12) checker for the keywords contracts/source-event.schema.json uses: type, const,
 * enum, required, properties, additionalProperties (false), minimum, minLength, pattern, format date-time, anyOf,
 * not. It throws on any other keyword, so the schema cannot silently grow past what the tests check.
 * (ajv generates code with `new Function`, which the Workers runtime forbids.)
 */
import schemaJson from "../../../contracts/source-event.schema.json";

type Schema = Record<string, unknown>;
const KNOWN = new Set([
	"$schema",
	"$id",
	"title",
	"description",
	"type",
	"const",
	"enum",
	"required",
	"properties",
	"additionalProperties",
	"minimum",
	"minLength",
	"pattern",
	"format",
	"anyOf",
	"not",
]);
const RFC3339 = /^\d{4}-\d{2}-\d{2}T\d{2}:\d{2}:\d{2}(\.\d+)?(Z|[+-]\d{2}:\d{2})$/;

export const sourceEventSchema = schemaJson as Schema;

function typeOf(v: unknown): string {
	if (v === null) return "null";
	if (Array.isArray(v)) return "array";
	if (typeof v === "number") return Number.isInteger(v) ? "integer" : "number";
	return typeof v;
}

function matchesType(v: unknown, t: string): boolean {
	const actual = typeOf(v);
	return actual === t || (t === "number" && actual === "integer");
}

export function validate(value: unknown, schema: Schema = sourceEventSchema, path = "$"): string[] {
	const errors: string[] = [];
	for (const k of Object.keys(schema)) if (!KNOWN.has(k)) throw new Error(`schema keyword not supported: ${k}`);
	if (schema.type !== undefined) {
		const types = Array.isArray(schema.type) ? (schema.type as string[]) : [schema.type as string];
		if (!types.some((t) => matchesType(value, t)))
			return [`${path}: expected ${types.join("|")}, got ${typeOf(value)}`];
	}
	if ("const" in schema && value !== schema.const) errors.push(`${path}: expected ${JSON.stringify(schema.const)}`);
	if (Array.isArray(schema.enum) && !schema.enum.includes(value)) errors.push(`${path}: not one of ${schema.enum}`);
	if (typeof value === "number" && typeof schema.minimum === "number" && value < schema.minimum) {
		errors.push(`${path}: below ${schema.minimum}`);
	}
	if (typeof value === "string") {
		if (typeof schema.minLength === "number" && value.length < schema.minLength) errors.push(`${path}: too short`);
		if (typeof schema.pattern === "string" && !new RegExp(schema.pattern, "u").test(value)) {
			errors.push(`${path}: does not match ${schema.pattern}`);
		}
		if (schema.format === "date-time" && (!RFC3339.test(value) || Number.isNaN(Date.parse(value)))) {
			errors.push(`${path}: not an RFC 3339 date-time`);
		}
	}
	if (Array.isArray(schema.anyOf) && !schema.anyOf.some((s) => validate(value, s as Schema, path).length === 0)) {
		errors.push(`${path}: matches none of anyOf`);
	}
	if (schema.not !== undefined && validate(value, schema.not as Schema, path).length === 0) {
		errors.push(`${path}: matches a forbidden schema`);
	}
	if (typeOf(value) === "object") {
		const o = value as Record<string, unknown>;
		const props = (schema.properties ?? {}) as Record<string, Schema>;
		for (const r of (schema.required ?? []) as string[]) if (!(r in o)) errors.push(`${path}.${r}: required`);
		for (const [k, v] of Object.entries(o)) {
			if (props[k] !== undefined) errors.push(...validate(v, props[k], `${path}.${k}`));
			else if (schema.additionalProperties === false) errors.push(`${path}.${k}: not allowed`);
		}
	}
	return errors;
}
