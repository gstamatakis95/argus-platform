// Writes wrangler.deploy.json (git-ignored): wrangler.jsonc plus the ids of one account, which are never committed.
// The deploy workflow runs it with values from Terraform, then `wrangler deploy --config wrangler.deploy.json --env dev`.
//
//   VPC_SERVICE_ID       the Workers VPC service that leads to the machine (bound as ORIGIN)
//   ACCESS_TEAM_DOMAIN   the Cloudflare Access team's address
//   ACCESS_AUD           the audience tag of the Access application in front of the Worker
//
// It also reads the page that sync-assets.mjs wrote before, for the scripts that the page may run beside its own.
import { readFileSync, writeFileSync } from "node:fs"
import { fileURLToPath } from "node:url"
import { experimental_readRawConfig as readRawConfig } from "wrangler"
import { scriptSources } from "../src/http.ts"

const ENV = "dev"
const input = new URL("../wrangler.jsonc", import.meta.url)
const output = new URL("../wrangler.deploy.json", import.meta.url)

const need = (name) => {
	const value = process.env[name]?.trim()
	if (!value) throw new Error(`${name} is not set: apply the cloudflare stack first`)
	return value
}

const { rawConfig: config } = readRawConfig({ config: fileURLToPath(input) })

const id = need("VPC_SERVICE_ID")
const team = need("ACCESS_TEAM_DOMAIN").replace(/^https?:\/\//, "")
const target = config.env[ENV]
target.vpc_services = [{ binding: "ORIGIN", service_id: id }]
Object.assign(target.vars, { ACCESS_TEAM_DOMAIN: `https://${team}`, ACCESS_AUD: need("ACCESS_AUD") })
target.vars.PAGE_SCRIPTS = await scriptSources(readFileSync(new URL("../public/index.html", import.meta.url), "utf8"))
writeFileSync(output, `${JSON.stringify(config, null, "\t")}\n`)
