# `Org` (TypeScript SDK)

`new anvil.Org({...})` manages an AWS Organization. The design lives in
[`contributing/design/org/`](../../../../contributing/design/org/README.md); this folder is the
implementation, one folder per feature so each is easy to find.

## Layout

```
org/
├── index.ts          Org class: plan every feature, then create in order, then outputs
├── config.ts         OrgConfig: one line per feature, types imported from the features
├── context.ts        ctx for run() (ctx.guardrails, ctx.ou, …)          (when run() lands)
├── discovery.ts      what the CLI's discovery run (ANVIL_BUILD_MODE) needs
├── shared/           used by several features, no feature logic          (as needed)
│   ├── errors.ts     config errors, "did you mean"
│   ├── naming.ts     resource names, tag keys
│   ├── policy.ts     policyDocument(), policyFile(), minify, size checks
│   └── providers.ts  management and per-account providers
├── ous/              04-ou-layout
├── accounts/         05-accounts (import today; core accounts, workloads, automation role, readiness, setup next)
├── guardrails/       06-guardrails
│   └── rules/        one file per baseline rule (denyLeaveOrg.ts, allowedRegions.ts, …)
├── breakGlass/       02-break-glass (emergency account, OrganizationAccountAccessRole, alerts)
├── security/         07-security-services (cloudtrail.ts, logArchive.ts, guardduty.ts, …)
├── identityCenter/   08-identity-center (permissionSets.ts, assignments.ts, presets.ts)
└── notifications/    09-notifications (topic.ts, watch.ts)
```

`ous/`, `accounts/` (with `core.ts`, the core accounts by name) and
`guardrails/` (the first baseline rules, plus the opt-in `allowedRegions`
in its own policy) exist so far; break glass's role is
created by the `OrgAccount` provider resource. The rest are added as each
feature is built.

Custom resources with their own create/update/delete logic (like
`OrgImportedAccount`) live in the Go provider (`provider/aws/org*/`), so all
three SDKs share one implementation; `create.ts` files use them like any
other Anvil resource.

## Guardrails

`guardrails/plan.ts` packs the baseline rules into one policy per target
(`anvil-baseline`, `anvil-suspended`, `anvil-break-glass`). Opt-in rules
come from `guardrails` in config (`guardrails/config.ts`); a rule with its
own `policy` name gets a policy of its own. Today that's `allowedRegions`
→ `anvil-allowed-regions` at Root:

```ts
guardrails: {
  // global services always exempt; acm + waf allowed in us-east-1 by default
  allowedRegions: { regions: ['ap-southeast-2'] },
  // opt in to Lambda@Edge (SvelteKitSite edge-oac):
  // allowedRegions: { regions: ['ap-southeast-2'], usEast1: { lambdaEdge: true } },
  // no CloudFront at all:
  // allowedRegions: { regions: ['ap-southeast-2'], usEast1: { acm: false, waf: false } },
}
```

- **Replacing a hand-made region SCP:** region SCPs intersect, so a region
  must be allowed by every one that applies. Turn `allowedRegions` on with
  the same regions, deploy, then detach the console policy.
- **Always exempt**, from every region: global services (IAM,
  Organizations, STS, Route 53, CloudFront, Support, billing), sign-in and
  Identity Center, CloudWatch and CloudWatch Logs reads, KMS, Config, Access
  Analyzer, Service Quotas and CloudShell (`globalServiceActions` in
  `rules/allowedRegions.ts`). Log writes are never exempt that way.
- **WAF logs hold client IPs, URIs and headers** and CloudFront-scope WAF
  logs live in us-east-1. For data residency set `usEast1.waf: false` or keep
  WAF logging off.
- **Lambda@Edge runs worldwide** whatever the SCP says, so `lambdaEdge` is
  off by default; turning it on also limits us-east-1 Lambda to what an edge
  function needs.
- Every policy's size is checked in `planGuardrails` (10,240 characters), so
  an oversized one fails discovery, before any AWS call.
- A rule's `preview` lines go to the CLI through discovery and are printed
  before Pulumi's preview (`cmd/anvil/cmd/org_guardrails.go`).

Tests (`guardrails/guardrails.test.ts`, node's runner, not in the build):

```bash
npx tsc --outDir /tmp/anvil-org-test --module commonjs --target ES2020 --strict --esModuleInterop --skipLibCheck org/guardrails/guardrails.test.ts && node --test /tmp/anvil-org-test/guardrails/guardrails.test.js
```

(from `sdk/nodejs`, after the overlay is copied in.)

## Rules

- **Every feature folder has the same three files**, with plain names (the
  folder says which feature):
  - `config.ts`: the feature's public config types and their docs.
  - `plan.ts`: a pure `plan…` function that validates that part of the
    config and returns what to create. No AWS calls. Errors say exactly
    what to fix.
  - `create.ts`: a `create…` function that makes the resources from the plan.
  Extra files in a feature folder are for its sub-parts (e.g.
  `guardrails/pack.ts`, `security/guardduty.ts`).
- **`config.ts` at the top only assembles `OrgConfig`**, one line per
  feature, importing each feature's types.
- **`index.ts` holds no feature logic**: it plans every feature first (so a
  bad config fails in discovery, before any AWS call), then creates them in
  order and sets outputs.
- **Guardrail rules are one file each** in `guardrails/rules/`: the rule's
  statement, exemptions and docs together.
- **Python and Go mirror these folder and file names**, in each language's
  conventions, so a feature has the same name in all three SDKs.

The CLI side is `cmd/anvil/cmd/org*.go`: `org.go` (commands), `org_project.go`
(anvil.org.yaml, discovery), `org_preflight.go`, `org_state.go`, and more
`org_*.go` files as features need them.
