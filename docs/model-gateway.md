# One gateway for model calls

The calls that the platform pays for can go through [Datadog AI Gateway](https://docs.datadoghq.com/ai_gateway/). It holds the keys of Anthropic and OpenRouter, counts what is spent, and slows down a loop that runs away. It is **off** until its keys are in Datadog.

<picture><source media="(max-width: 1199px)" srcset="diagrams/model-gateway-phone.svg">
<img src="diagrams/model-gateway.svg" alt="The platform's own calls pass argus's limits and then the gateway's. A customer's key goes straight to its provider"></picture>

Only the platform's own calls take this road. argus-core and its benchmarks talk to the provider directly, and so will a customer's own key once customers can bring one.

## Two sets of limits

| | In argus | In the gateway |
| --- | --- | --- |
| Counts | one run | everything the platform spends |
| Acts | before the call, so a run never passes its cap | after the answer, so it can go over a little |
| If it breaks | the call is refused | the call goes through |
| Good for | the exact limit | a second net, and one place to look |

So the gateway never replaces the budget in [`argus.yaml`](configuration.md). A spending cap set at the provider itself is the last net.

| Limit | Standard | Name in Terraform |
| --- | --- | --- |
| Spend in a month | $50, a warning at 80% | `ai_gateway_monthly_budget_usd` |
| Calls in a minute | 300 | `ai_gateway_requests_per_minute` |
| Tokens sent in a minute | 2 million | `ai_gateway_input_tokens_per_minute` |
| What happens above them | calls are refused | `ai_gateway_enforce`. With `false` there is only an alert |

With another provider or new models, start with alerts and refuse calls once the spend in Datadog matches the bill.

When the gateway refuses a call, argus does this:

| Answer | Meaning | argus |
| --- | --- | --- |
| 402 | the month's budget is used up | stops, and does not try another provider |
| 429 | too many calls in a minute | waits as long as the answer says, then tries again |
| 5xx | the gateway or the provider is down | tries four times, then asks the other provider |

## Turn it on

1. In Datadog, open [AI Gateway, Providers](https://app.datadoghq.eu/llm/gateway/providers) and add two providers. Paste each key there and nowhere else. This is by hand because Datadog has no API that takes these two keys. Use a key made for the platform, with a cap of its own.

   | Provider | Slug, which can never change | Address |
   | --- | --- | --- |
   | Anthropic | `argus-anthropic` | |
   | Custom | `argus-openrouter` | `https://openrouter.ai/api/v1` |

2. Put the ids of both into the 1Password item `datadog/ai-gateway`, field `accounts`. On GitHub it is `ai_gateway_accounts` in `TFVARS_DATADOG`. One provider alone works too.

   ```json
   {"anthropic": {"integration_account_id": "<id>", "provider_id": "<id>"},
    "openrouter": {"integration_account_id": "<id>", "provider_id": "<id>"}}
   ```

3. Give the Terraform app key the scopes `ai_gateway_config_read`, `ai_gateway_config_write`, `user_access_read`, `user_access_manage` and `service_account_write`.
4. Apply `aws`, which makes the empty entry for the token, then `datadog`. Then [deploy](hosting.md#a-deploy).

Terraform takes over the two providers and makes a service account whose token can call models and nothing else. The deploy copies that token to Secrets Manager and adds the gateway to `argus.yaml`.

**From then on the service has a model**, so Ask and other steps that worked by rules start to make paid calls. `settings: {llm: {off: true}}` stops that.

## Go back to direct calls

The gateway is only an address in `argus.yaml`. Leave it out and set `ANTHROPIC_API_KEY`, or name OpenRouter itself:

```yaml
models:
  providers:
    - {kind: openai, name: openrouter, url: https://openrouter.ai/api/v1, key_env: OPENROUTER_API_KEY}
```

In the cloud, empty `accounts` and apply `datadog` with `TF_ALLOW_DESTROY=1`, because that removes the gateway. Then deploy.

## Good to know

- OpenRouter is asked first and Anthropic steps in, with the same Claude models at both. `ai_gateway_order` turns that around.
- `mistral-5-flash` can be chosen for a step as well. Only OpenRouter has it.
- A new model needs a line in `ai_gateway_models` and, for OpenRouter, its price in `ai_gateway_prices`, so that argus's own budget counts it. Datadog reads OpenRouter's prices by itself.
- Prompts pass through Datadog. It keeps the numbers of a call and not its text, unless somebody changes the data capture there.
- AI Gateway is a preview at Datadog, so details may change.
