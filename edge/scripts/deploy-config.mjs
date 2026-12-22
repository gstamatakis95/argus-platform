// Writes wrangler.deploy.json (git-ignored): wrangler.jsonc plus the ids of one account, which are never committed.
// The deploy workflow runs it with values from Terraform, then `wrangler deploy --config wrangler.deploy.json --env dev`.
//
//   VPC_SERVICE_ID       the Workers VPC service that leads to the machine (bound as ORIGIN and ACCESS)
//   ACCESS_TEAM_DOMAIN   the Cloudflare Access team's address
//   ACCESS_AUD           the audience tag of the Access application in front of the Worker
import { writeFileSync } from "node:fs";
import { fileURLToPath } from "node:url";
import { experimental_readRawConfig as readRawConfig } from "wrangler";

const ENV = "dev";
const input = new URL("../wrangler.jsonc", import.meta.url);
const output = new URL("../wrangler.deploy.json", import.meta.url);

const need = (name) => {
	const value = process.env[name]?.trim();
	if (!value) throw new Error(`${name} is not set: apply the cloudflare stack first`);
	return value;
};

const { rawConfig: config } = readRawConfig({ config: fileURLToPath(input) });

const id = need("VPC_SERVICE_ID");
const team = need("ACCESS_TEAM_DOMAIN").replace(/^https?:\/\//, "");
const target = config.env[ENV];
target.vpc_services = ["ORIGIN", "ACCESS"].map((binding) => ({ binding, service_id: id }));
Object.assign(target.vars, { ACCESS_TEAM_DOMAIN: `https://${team}`, ACCESS_AUD: need("ACCESS_AUD") });
writeFileSync(output, `${JSON.stringify(config, null, "\t")}\n`);
