#!/usr/bin/env node
/**
 * Copies the workbench UI into ./public (git-ignored), which wrangler.jsonc serves as static assets.
 *
 * Source, first that exists (the core package is being moved into core/):
 *   ../../core/src/ontosvc/static/app
 *   ../../src/ontosvc/static/app
 * The files land under public/app/ (the URLs the UI uses: /app/app.css, /app/js/main.js) and the UI's
 * index.html also becomes public/index.html, so `/` serves the workbench as the lab server does.
 * With neither source present it writes a placeholder index.html and exits 0.
 */
import { cpSync, existsSync, mkdirSync, rmSync, writeFileSync } from "node:fs";
import { dirname, join, resolve } from "node:path";
import { fileURLToPath } from "node:url";

const edge = resolve(dirname(fileURLToPath(import.meta.url)), "..");
const repo = resolve(edge, "..", "..");
const candidates = [
	join(repo, "core", "src", "ontosvc", "static", "app"),
	join(repo, "src", "ontosvc", "static", "app"),
];
const source = candidates.find((dir) => existsSync(join(dir, "index.html")));
const publicDir = join(edge, "public");

rmSync(publicDir, { recursive: true, force: true });
mkdirSync(publicDir, { recursive: true });
if (source === undefined) {
	writeFileSync(
		join(publicDir, "index.html"),
		"<!doctype html><title>Argus</title><p>Workbench UI not synced: no core static/app directory found.</p>\n",
	);
	console.warn(`sync-assets: no UI found in ${candidates.join(" or ")}; wrote a placeholder`);
} else {
	cpSync(source, join(publicDir, "app"), { recursive: true });
	cpSync(join(source, "index.html"), join(publicDir, "index.html"));
	console.log(`sync-assets: copied ${source} to ${publicDir}`);
}
