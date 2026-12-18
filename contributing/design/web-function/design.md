# WebFunction: a Node server on Lambda Web Functions

**Status:** Plan, December 2026. Nothing built. The spike ran (§9a), and D1–D8 are approved. This doc is the plan to approve
before work starts.

**Scope: `WebFunction` only** . It's an Anvil component that runs a plain
Node HTTP server (Express, Hono, Fastify, `node:http`) on a Lambda Web Function behind CloudFront.

Framework components (React) and moving `SvelteKitSite` off the Lambda Web Adapter are **not
part of this plan**. §6–§7 only record what was learned about them, so WebFunction's shared
pieces don't block them later.

---

## 1. Platform facts (verified December 2026)

Sources: the AWS Lambda and CloudFront developer guides, Lambda quotas, and the Terraform
provider docs and changelog. Links are at the end.

| Area | Fact |
|---|---|
| Regions | us-east-1, us-east-2, us-west-2, ap-northeast-1, eu-west-1. **Not ap-southeast-2.** |
| Runtime | Node.js 24, arm64 only |
| Sizing | **No memory/CPU setting.** Each environment is fixed at 2 vCPU, 2 GB and 512 MB `/tmp`. The default V8 heap is 1 GB; raise it with `NODE_OPTIONS=--max-old-space-size`. Scaling is by number of environments. |
| Concurrency | `maxConcurrencyPerEnvironment` 1–128, default 64 |
| Timeout | `timeoutSeconds` 3–900, default 30. For streaming responses it bounds the whole stream. |
| Package | 512 MB unzipped, from a **versioned S3 object**. Lambda runs `index.js` at the package root. |
| Startup | Must listen on `AWS_LAMBDA_HTTP_ENDPOINT` (`host:port`) within **10 s**. `PORT` is not set. |
| Shutdown | Lambda stops routing, in-flight requests finish (best effort), then SIGTERM with **≤1 s** to clean up |
| Protocol | HTTP/1.1. GET/HEAD/POST/PUT/PATCH/OPTIONS/DELETE. 128 KiB header limit. `Upgrade`/`Connection` are stripped, so **no WebSockets**. Streaming responses are supported. |
| Env vars | 32 KB total. Set per revision, so immutable. `AWS_*` and `AWS_LAMBDA_*` names are reserved. AWS says secrets belong in Secrets Manager/SSM. |
| Revisions | Immutable snapshot of code and config. Max 50: Lambda **auto-deletes** the oldest unused revisions past 50 and never deletes one with traffic. A revision with non-zero weight can't be deleted (conflict). |
| Endpoints | Up to 10 per function. Types `HomeRegion`, `MultiRegion` or `PerRegion`; auth `IamAuth` or `ApplicationManaged`. `LatestRevision` moves 100% of traffic to a new revision once it's Active. `Disabled` uses explicit weights (≤2 revisions) for canary rollouts. |
| Logs | `/aws/lambda/web/{fn}` plus a `/aws/lambda/web/{fn}.local` companion per Region that serves requests. Created by default with **no retention**. A custom group can be set on the revision; names under `aws/` are rejected. |
| VPC | Through an **egress network connector** (HomeRegion only, one per revision). It isn't in the Terraform or classic Pulumi providers yet. |

**CloudFront in front of a Web Function:**

| Rule | Consequence |
|---|---|
| OAC origin type `lambda`, signing `always-amz-auth` only. `sigv4` for regional endpoints, `sigv4a` for global ones. | A new OAC; the existing Lambda OAC uses `always`. |
| POST/PUT/PATCH are signed `UNSIGNED-PAYLOAD` | **No `x-amz-content-sha256` needed: the edge signer and its 1 MB limit go away.** |
| Lambda@Edge origin-request/origin-response triggers are **rejected** on these behaviors | `edge-oac` can't exist here |
| The endpoint must be `IamAuth`. The resource policy allows `lambda:InvokeWebFunctionEndpoint` for `cloudfront.amazonaws.com`, conditioned on `aws:SourceArn` = distribution. It is attached to the **function** ARN, with the resource set to the **endpoint** ARN. One policy per function. | Anvil owns the whole policy |
| Host must not be forwarded: use `AllViewerExceptHostHeader` | Already what sites use |
| The viewer `Authorization` header is **kept**, but for GET/HEAD it is dropped unless it's **in the cache policy** | See decision D3 |
| A cache policy with all TTLs 0 **can't** have anything in its cache key: apply fails ([terraform-provider-aws#50980](https://github.com/hashicorp/terraform-provider-aws/issues/50980)). No managed policy disables caching and includes `Authorization`. | See decision D3 |
| `IamAuth` endpoints stay reachable directly by IAM principals **in the account** that are allowed by IAM | See decision D2 |

The items the docs left open were tested in the spike (§9a). Pricing is still unchecked (the
pricing page didn't load).

## 2. Provider support

Classic **pulumi-aws v7.55.0** (bridges Terraform `hashicorp/aws` v6.73.0) has the four resources.
They're confirmed in the locally installed plugin:

| Token | Role |
|---|---|
| `aws:lambdaweb/function:Function` | Name and tags. Created through Cloud Control, so the deploy role needs `cloudformation:*Resource*`. |
| `aws:lambdaweb/functionRevision:FunctionRevision` | Code (S3 bucket/key/version), runtime, role, env, timeout, concurrency, logging, KMS |
| `aws:lambdaweb/functionEndpoint:FunctionEndpoint` | Endpoint, auth type, deployment mode, weights, scaling and throttle limits |
| `aws:lambdaweb/resourcePolicy:ResourcePolicy` | The function's resource policy |

The work needed is to bump `github.com/pulumi/pulumi-aws/sdk/v7` in `provider/go.mod` from v7.23.0
to v7.55.0. The upstream schema cache already resolves v7.55.0. That's 32 minor versions, so it
is **step 0**, on its own branch, with a preview of each existing component. Neither aws-native
nor the raw API is needed. aws-native only matters later for network connectors.

As done (step 0): pulumi-aws v7.55.0 needs **Go 1.26.6** (go.mod, go.work, release workflow,
CONTRIBUTING), and its `pulumi/sdk` pulled `pulumi/pkg` along. The old `pulumi-go-provider` v1.3.1
didn't compile against that, so it went to **v1.8.1**, with `pulumi/sdk` and `pulumi/pkg` at
v3.278.0. Previews of the existing components were identical before and after the bump.

## 3. Architecture

```
                 ┌───────────────────────── awssite (shared) ─────────────────────────┐
                 │ Hosting: WAF · origin protection · security headers · viewer fn     │
                 │ SiteDomain: ACM · Route53/Cloudflare · www redirect                │
                 │ BuildCloudFrontArgs(origin ServerOrigin, static *StaticOrigin)      │
                 │ ServerOrigin ── FunctionURLOrigin (today)  ── WebFunctionOrigin (new)│
                 │ StaticOrigin: assets bucket · S3 OAC · bucket policy · uploads     │
                 └────────────────────────────────────────────────────────────────────┘
                     ▲                    ▲                          ▲
             WebFunction (this plan)  <React>Site (later)    SvelteKitSite (later: compute)
             server only             server + static          server + static
```

### 3.1 Changes to existing code: add-only, nothing deleted

There are no users yet, and the Lambda Web Adapter path will be removed once Web Functions are GA.
So `WebFunction` is **added beside** the existing site code, and nothing is moved or deleted now.
`SvelteKitSite` keeps working exactly as it does. The larger `ServerOrigin` refactor waits until
`SvelteKitSite` itself moves to Web Functions and the LWA code goes away.

Reused as-is from `internal/awssite`: `Hosting` (WAF, origin protection, security headers,
viewer-request function), `SiteDomain` (ACM, Route53/Cloudflare, DNS records), `OACName`,
`ResolveSecurityHeaders`, and the CloudFront builder.

Small, backward-compatible additions to shared code:
1. **`BuildCloudFrontArgs`:** the S3 origin becomes optional (WebFunction has none), and the
   server origin's OAC and default cache policy become parameters. Existing callers pass what
   they pass today.
   As built: `Bucket` may be nil (no S3 origin), and a new `OriginReadTimeout` field sets the
   custom origin's read timeout.
2. **Protection:** as built, a separate `ResolveWebFunctionProtection` rather than a
   parameterized `ResolveProtection`, so SvelteKit's code path isn't touched. `none | oac`,
   default `oac` (D1); `none` warns if a WAF or origin protection is set.
3. **`Hosting`:** `HostingInputs.WebFunction` skips the Function URL Lambda OAC and the edge
   signer, so WebFunction doesn't get them.
4. **Build manifest:** `shared.AppendManifestFunction` appends a raw entry and keeps everything
   else in the file as it is. `aws.Lambda` uses it too; its old writer would have dropped
   WebFunction's fields.

**Exit criterion:** `SvelteKitSite` unit tests pass unchanged, and a SvelteKit test app still
deploys and serves.

### 3.1a Where the code lives

Naming: `WebFunction` is the plain server. Framework components later are `<Framework>Site`
(`SvelteKitSite`, `TanStackStartSite`, …) and reuse the internal pieces; they don't nest the
`WebFunction` component.

```
provider/aws/webfunction/            webfunction.go (Args, outputs, Name()/RoleARN(); the only file the
                                     schema generator reads), component.go (NewWebFunction),
                                     manifest.go (build-mode entry), validate.go, tests, schema.json
provider/internal/awssite/           origin_webfunction.go (new);
                                     cloudfront.go, hosting.go, protection.go (small additive changes)
provider/internal/shared/manifest.go shared "append to build manifest" helper
provider/internal/shared/naming.go   name limits for "web" and "web-oac"
provider/cmd/anvil/main.go           register NewWebFunction
cmd/anvil/cmd/build.go               case anvil:aws:WebFunction
cmd/anvil/cmd/bundler/               webserver.go (format, banner, source maps, metafile),
                                     inputs.go (D4f hashing, globs, lockfile), bootcheck.go (D8),
                                     zip.go (ZipEntries), aws/webfunction.go (stage, zip, cache)
scripts/generate-site-schemas/       WebFunction entry and its two enums
scripts/grants/configs/              webfunction-config.ts (GrantTargetConfig; no security group
                                     method, so that property is now optional in the generator)
sdk/overlays/go/endpoint_grants.go   WebFunctionTarget for Go grants
contributing/design/web-function/design.md          this doc
```

Generated SDKs as usual. Component docs in anvil-fe. The owner deploys the test app themselves.
The spike is a throwaway program outside the repo.

### 3.2 Web Function origin (new, `awssite/origin_webfunction.go`)

Per component instance:

| # | Resource | Notes |
|---|---|---|
| 1 | Code bucket | Private, versioned, SSE, public access blocked, no CloudFront access. **Bucket policy** lets `lambda.amazonaws.com` `s3:GetObject`/`s3:GetObjectVersion`, conditioned on `ArnLike aws:SourceArn = <function ARN>*` (the caller is the revision ARN, a sub-path, so `StringEquals` fails). A revision copies its code at creation (§9a), so a lifecycle rule can expire noncurrent versions (1 day). |
| 2 | Code object | `server.zip`. Its `versionId` pins the revision, so changed code means a new revision. |
| 3 | Execution role | `lambda.amazonaws.com` trust. Logs policy scoped to the two log groups below, **not** `AWSLambdaBasicExecutionRole`. Grants attach here. |
| 4 | Log groups | Lambda's default names, `/aws/lambda/web/{physical}` and `/aws/lambda/web/{physical}.local`, **pre-created** by Anvil with retention from the `logRetention` input, **default 30 days**. Using the default names means nothing to set on the revision (custom groups were not tested in the spike), and Anvil owning them fixes the orphaned, no-retention groups §9a found. Removed on destroy. |
| 5 | Function | Physical name via `provider.PhysicalName(stage, name, "web", stageId)` |
| 6 | Revision | `nodejs24.x`, role, env, `timeoutSeconds`, `maxConcurrencyPerEnvironment`, log config. **`RetainOnDelete`**, so a deploy never deletes the old revision; Lambda's cleanup at 50 does. This gives rollback history. (Pulumi reads the flag from state, so it must be set from the revision's first create; that's automatic in a new component.) |
| 7 | Endpoint | `HomeRegion`, `LatestRevision`. `IamAuth` under `oac`, `ApplicationManaged` under `none`. Optional `scalingConfig`/`throttleConfig` from inputs. |
| 8 | OAC | `lambda`, `always-amz-auth`, `sigv4`. Only under `oac`. |
| 9 | Resource policy | Only under `oac`, after the distribution exists. Allow for CloudFront scoped to this distribution, plus the D2 Deny for everyone else. Under `none` there is none: Lambda doesn't evaluate a resource policy for an `ApplicationManaged` endpoint. |
| 10 | Cache policy | Managed `CachingDisabled` (D3, confirmed by the spike). No custom policy. |

Destroy order: resource policy → distribution → endpoint → function. Verified in the spike: deleting the function removes its retained revisions too, so `RetainOnDelete` leaves nothing behind.

## 4. Decisions

**Guiding principle: fastest possible push-to-live.** Every choice favors the smallest upload
and the shortest path from a code change to serving traffic. A code-only deploy should touch
just the zip and a new revision, never the CloudFront distribution (distribution updates take
minutes). The spike measures the real time from `anvil deploy` to the new revision serving
traffic.

### D1. Protection is `"none" | "oac"`, default `"oac"` (**approved**)

`edge-oac` only existed to hash request bodies, and CloudFront now does without it. `oac` has
no app-visible cost, so it's the default, not only when a WAF is attached. `edge-oac` on a
Web Function is an error that says why. `"none"` is only ever an explicit opt-out.

- *An API with no WAF:* `oac`. A direct hit on `*.lambda-web.ap-northeast-1.on.aws` gets 403.
- *A WAF attached, with a 5 MB upload:* works. Under today's `edge-oac` it hit the 1 MB limit.
- *`protection: "none"`:* the endpoint is public at its own domain. Allowed. With a WAF or origin
  protection on it's a **warning, not an error** ("the endpoint is public, so the WAF/proxy can
  be bypassed"), which matches the site components. An org SCP can deny creating
  `ApplicationManaged` endpoints.

**With Cloudflare** (`dns.cloudflare`, optionally `originProtection`), there are two locks, one
per hop:

```
Browser ─► Cloudflare (proxy, its WAF) ─► CloudFront ─► Web Function endpoint
            adds x-origin-secret        checks secret   IamAuth: only this distribution
            (Transform Rule, by Anvil)   (viewer fn)     (OAC + resource policy)
```

- *Cloudflare proxied, `originProtection: true`:* Cloudflare → CloudFront is locked by the origin
  secret, and CloudFront → endpoint by OAC. Neither hop can be skipped. This reuses the existing
  site code unchanged.
- *Cloudflare proxied, no origin protection:* CloudFront's own `*.cloudfront.net` domain still
  answers directly, so Cloudflare's WAF can be bypassed there. The endpoint is still locked by
  OAC. Same as sites today.
- *Cloudflare DNS only (`proxied: false`):* Cloudflare is just DNS pointing at CloudFront.
  Everything else is the same as with Route53.

Pointing Cloudflare **straight at the endpoint**, without CloudFront, isn't supported.
Cloudflare can't SigV4-sign, so the endpoint would have to be `ApplicationManaged` (public), and
checking the origin secret would fall to the app, which Anvil never requires.

### D2. Same-account direct access: Deny statement in the resource policy (**approved**)

For a caller in the same account, its own IAM policy is enough. So without more, any identity
allowed `lambda:InvokeWebFunctionEndpoint` (`AdministratorAccess`, `PowerUserAccess`,
`AWSLambda_FullAccess`, CI roles with `lambda:*`) can sign requests straight to the endpoint.
That skips the WAF, origin protection and security headers, and lets it forge headers the app
may trust from CloudFront (`CloudFront-Viewer-Country`, `X-Forwarded-For`).

Under `oac`, Anvil's resource policy carries a second statement:

```json
{ "Sid": "DenyAllButThisDistribution", "Effect": "Deny", "Principal": "*",
  "Action": "lambda:InvokeWebFunctionEndpoint", "Resource": "<endpoint arn>",
  "Condition": { "StringNotEquals": { "aws:SourceArn": "<distribution arn>" } } }
```

An explicit Deny beats every Allow, including an admin's. Getting past it means editing the
policy, which CloudTrail logs and the next Anvil deploy reverts. Anvil owns the whole policy,
so nothing else conflicts with it. Under `none` it's not added: `ApplicationManaged` endpoints
aren't checked against the policy.

- *A developer with admin access:* a direct call returns 403. Use the CloudFront URL.
- *A leaked CI key:* can't reach the API around the WAF without a logged policy change.
- *An org with stricter needs:* adds the Org component's SCP (later) on top. It denies the action
  to everything except CloudFront and denies creating `ApplicationManaged` endpoints.

**Must be proven in the spike:** a missing `aws:SourceArn` (on direct IAM calls) counts as a
match for `StringNotEquals`, while CloudFront requests still succeed. If the Deny blocked
CloudFront, the site would go down.

### D3. `Authorization` always reaches the app (**approved**)

CloudFront strips `Authorization` from GET/HEAD unless it's in the cache policy. An origin
request policy can't name it, and an all-zero-TTL cache policy can't hold it. WebFunction always
forwards it. **There is no input**, because there's no downside worth a switch.

**Spike result: managed `CachingDisabled` + `AllViewerExceptHostHeader` delivers `Authorization`
on GET.** That is what WebFunction uses: zero caching and no custom policy. The custom-policy
plan below is kept for reference, in case AWS changes the behavior.

**Former plan:** a custom cache policy, the industry-standard fix (aws-cdk#13441 and #13408; AWS's
guidance for API Gateway behind CloudFront; the Lambda Web Function OAC doc):

| Setting | Value |
|---|---|
| Min / Default / Max TTL | 0 / **0** / **1 s** |
| Cache key | **`Authorization`, all cookies, all query strings** |
| Compression | gzip + brotli normalized in the key |
| Origin request policy | `AllViewerExceptHostHeader` (unchanged) |

A response without `Cache-Control` is never cached. One that asks for caching is cached for at
most 1 s, and only for the same token, cookies and URL. Cookies are in the key as well, beyond
what OpenNext does, because Anvil can't assume an arbitrary app sets `Cache-Control` carefully.

**Spike check that may simplify this:** some AWS sources say `CachingDisabled` plus an
all-viewer-headers origin request policy forwards `Authorization` by itself. The Web Function
OAC doc says it doesn't. The spike sends `GET` with `Authorization: Bearer x` through both
setups. If plain `CachingDisabled` + `AllViewerExceptHostHeader` delivers it, Anvil uses that
(zero caching, no custom policy).

- *A bearer-token API (`GET /me`):* the token arrives. Nothing is cached.
- *A cookie-session API:* cookies arrive as before.
- *The app sets `Cache-Control: public, max-age=60`:* cached for at most 1 s per token, cookie
  and URL combination.
- *Edge case, to be documented:* CloudFront ignores `Vary` (except `Accept-Encoding`). An app that
  negotiates formats on the same URL by `Accept` **and** marks the response cacheable could serve
  the other format within that 1 s.

### D4. Bundling: CLI-side esbuild, like `aws.Lambda` (D4a **approved**: CLI for now; other avenues may be explored later)

WebFunction joins the existing build manifest (`.anvil/build-manifest.json`, type
`anvil:aws:WebFunction`). The CLI bundles it with the existing esbuild bundler into a single
`index.js` with dependencies inlined and the same build cache. Like `aws.Lambda`, the provider
reads the zip path from `anvil:fn-<name>` config.

- **Port prelude (D4b, approved):** an esbuild `banner` sets **`PORT` only** from
  `AWS_LAMBDA_HTTP_ENDPOINT` before user code runs. Apps keep `listen(process.env.PORT ?? 3000)`
  and run unchanged locally. Nothing is injected into app source.
  - `HOST` is left alone, because many apps use it as their public hostname for building links.
    It's set as well only if the spike shows that binding all interfaces is rejected; then the
    docs flag the conflict.
  - `PORT` is overwritten, not defaulted, because no other port can work. Preview warns if
    `environment` sets `PORT` while the prelude is on.
  - **`portPrelude: false`** turns it off. The app must then listen on
    `AWS_LAMBDA_HTTP_ENDPOINT` itself, and the docs show how.
- **Format (D4c, approved): `format: "esm" | "cjs"`, default `"esm"`.** In a CommonJS bundle,
  `import.meta.url` is `undefined` (breaking the ESM `__dirname` pattern) and top-level `await`
  fails the build. Both are common in servers.
  - `"esm"`: Anvil adds a `package.json` with `{"type":"module"}` to the zip, so Lambda's default
    `index.js` loads as ESM. A `createRequire(import.meta.url)` banner keeps CommonJS
    dependencies' dynamic `require()` working.
  - `"cjs"`: the escape hatch, the same output as `aws.Lambda`. No `package.json` is added.
  - `aws.Lambda` itself stays CommonJS; changing it isn't in this plan. The output size and start
    time are about the same for both formats.
- **Source maps (D4e, approved): on by default, `sourceMaps: false` to opt out.** A linked
  `index.js.map` (esbuild `linked`, so `index.js` ends with the `sourceMappingURL` comment Node
  needs; `external` leaves it out) goes in the zip with `sourcesContent: false` (positions only, about half the
  size, and no source text shipped). `NODE_OPTIONS=--enable-source-maps` is set on the revision
  and merged with any `NODE_OPTIONS` the user sets. Logs show `src/routes/orders.ts:42` instead of
  `index.js:1:48213`. Costs: about 0.5–1 MB more zipped for a typical bundle, a small cold-start
  cost (measured in the spike), and slower stack-trace creation for apps that throw heavily,
  which is why the opt-out exists.
- **Rebuild detection (D4f, approved):** the cache key is the content hash of the files esbuild
  actually read (its metafile), the nearest lockfile, everything matched by `files`, and the build
  settings (Anvil version, `format`, `portPrelude`, `sourceMaps`, target). An mtime+size fast path
  skips re-reading unchanged files. Zips are deterministic (fixed timestamps, stable order), so
  identical inputs give a byte-identical zip: no upload, no new revision. A test enforces this.
  The existing `aws.Lambda` cache only hashes the entry's folder and misses imported code outside
  it and dependency upgrades; that's tracked separately in anvil-cloud/anvil#167.
- **Native modules and runtime files (D4d, approved):**
  - Native modules (`.node` binaries: sharp, bcrypt, better-sqlite3, Prisma engines,
    `@node-rs/*`) can't be inlined, and they must be built for linux/arm64. v1 **fails the build**
    naming the package, with a pure-JS alternative where one exists (`bcrypt` → `bcryptjs`,
    `@node-rs/argon2` → `hash-wasm`).
  - **`files: ["emails/**", "sql/*.sql"]`** copies files the code reads at runtime into the zip,
    at their paths relative to the entry, so `new URL("./x", import.meta.url)` resolves the same
    as locally. They're part of the build-cache hash (D4f).
  - **Later:** `install: ["sharp"]` installs named packages for linux/arm64 into the zip's
    `node_modules` and keeps them out of the bundle, with its own cache keyed on package and
    version. Shipping the whole `node_modules` was rejected: large zips mean slow uploads and
    cold starts.

Framework components (later, not this plan) build in the provider like `SvelteKitSite`, because the
framework's own build produces the server.

### D5. Grants from day one (**approved**)

WebFunction implements `GrantTarget` (`Name()`, `RoleARN()`) and gets a `GrantTargetConfig` in
`scripts/grants/configs`, so every existing grant works as it does for `aws.Lambda`: buckets,
DynamoDB, queues, event buses, Kinesis, DSQL `grantConnect`, Lambda invoke. A `roleArn` output
allows extra policies through hatch or plain Pulumi.

- **One execution role per service, stable across deploys.** Every revision uses it, so grants
  persist. Each grant is its own scoped RolePolicy. Grants change only IAM, never the revision,
  so no rebuild, upload or new revision.
- **One server means one set of permissions.** Every route shares the role, so it holds the
  union of what all routes need: a bug in a low-risk route exposes the whole service's
  permissions. The docs recommend splitting by trust boundary: high-risk operations (payments,
  admin, PII export) go in a separate WebFunction or Lambda with only its own grants.
- **SDKs:** TypeScript and Python are generated from the config. Go follows the pending Go grants
  work.
- **No `grantInvoke`** (see §8).

Scenarios:
- *Reading a DynamoDB table:* `orders.grantRead(api)` plus `runtimeEnvironment: { TABLE: orders.name }`.
- *Connecting to DSQL:* `cluster.grantConnect(api, { role: "app" })`, the same as for a Lambda.
- *Adding a grant to a deployed API:* only an IAM policy changes.

`SvelteKitSite` isn't a grant target today. That's for the later SvelteKit work, not this plan.

### D6. Regions: no check (**approved**)

Anvil doesn't check regions or keep a region list. Choosing a region where Web Functions exist is
the user's job, and the service is expected to be generally available soon, so a list would only
go stale. In an unsupported region the deploy fails with AWS's own error. The component docs list
the regions at launch, with a link to AWS's region table.

### D7. Deploys: `LatestRevision` only (**approved**)

A new revision takes 100% of new requests once it's **Active**, and in-flight requests finish on
the old one. This is the fastest path: upload, then Active, then serving, with no second step.

- ~~A broken deploy should never take traffic.~~ **The spike disproved this.** A revision that
  exits on startup still becomes Active, takes 100% of traffic, and every request gets a 502. The
  deploy "succeeds". This needs a new decision (D8, open).
- **Rollback in v1:** redeploy the previous commit. Deterministic builds give the same zip, which
  becomes a new revision with the old code.
- **Canary deploys, weighted traffic and rollback to a retained revision are out of scope for
  Anvil.** They'll come from a separate release platform. Retained revisions (§3.2) give that
  platform something to route to. If it moves traffic itself (switching the endpoint to
  `Disabled` and setting weights), Anvil must not fight it on the next deploy. That's a
  design point for when the platform arrives, probably by Anvil ignoring endpoint deployment
  settings when told to.

## 5. `WebFunction` API

`WebFunction` is a standalone component for Node servers and APIs. Its internals (the Web
Function origin, the bundler pieces, the cache policy) are also the building blocks the later
`<Framework>Site` components reuse.

### Inputs

| Input | Type | Default | Notes |
|---|---|---|---|
| **`entry`** | string | (required) | Server file **without an extension**, relative to the project root, like `aws.Lambda`'s `handler` (`"services/api/server"`) |
| `environment` | map of string or Output | none | Runtime env vars. Outputs work. No build-time split. |
| `timeout` | number (s) | 30 | Per request, 3–900. Bounds the whole stream for streaming responses. |
| `performance` | `{ maxConcurrency?, maxEnvironments?, rateLimit? }` | see below | Scaling and throttling, grouped |
| `performance.maxConcurrency` | number | 64 | Requests per environment, 1–128 |
| `performance.maxEnvironments` | number | none | Scaling cap (≥2): a cost guard |
| `performance.rateLimit` | number (req/s) | none | Endpoint throttle. Only 0, 100–1000 in steps of 100, or 2000–10000 in steps of 1000; validated in preview. |
| `domain` | string | none | Same as the sites: stage-aware, with an ACM certificate |
| `dns` | `{ zone?, route53?, cloudflare?, manual? }` | auto | Same as the sites |
| `protection` | `"oac" \| "none"` | `"oac"` | D1 |
| `waf` | `{ arn }` | none | Same as the sites |
| `originProtection` | boolean | false | Same as the sites (anvil-cloud/anvil#166 would change this) |
| `securityHeaders` | object | on | Same as the sites |
| `files` | string[] | none | Globs **relative to the project root**, copied into the zip at the same relative paths (D4d) |
| `format` | `"esm" \| "cjs"` | `"esm"` | D4c |
| `portPrelude` | boolean | true | D4b |
| `bootCheck` | boolean | true | D8: start the bundle locally before upload; fail the deploy if it doesn't listen within 10 s |
| `sourceMaps` | boolean | true | D4e |
| `logRetention` | `"7d" \| "30d" \| …` | `"30d"` | Same presets as `aws.Lambda` |
| `hatch` | map | none | `function`, `revision`, `endpoint`, `codeBucket`, `distribution`, `responseHeadersPolicy` |

Left out on purpose:
- `memory`: the platform has no setting.
- `runtime` and `architecture`: only Node 24 on arm64 exists.
- `wwwRedirect`: APIs don't need www pairing.
- `permissions`: use grants.
- `vpc`: no network connector support yet.

### Outputs

`url`, `endpointUrl`, `functionName`, `functionArn`, `roleArn`, `cloudFrontDistributionId`,
`dnsRecords`, `originSecret` (secret).

### 5.1 Examples

```ts
// Minimal
const api = new anvil.aws.WebFunction("api", { entry: "services/api/server" });

// Production API
const api = new anvil.aws.WebFunction("api", {
  entry: "services/api/server",
  domain: "api.example.com",
  waf: { arn: waf.arn },
  environment: { ORDERS_TABLE: orders.name, DB_ENDPOINT: db.endpoint },
  timeout: 15,
  performance: { maxConcurrency: 64, maxEnvironments: 50, rateLimit: 1000 },
});
orders.grantReadWrite(api);
db.grantConnect(api, { role: "app" });

// Cloudflare in front
new anvil.aws.WebFunction("api", {
  entry: "services/api/server",
  domain: "api.example.com",
  dns: { cloudflare: {} },
  originProtection: true,
});

// Runtime files, CommonJS, no source maps
new anvil.aws.WebFunction("mailer", {
  entry: "services/mailer/server",
  files: ["services/mailer/templates/**"],
  format: "cjs",
  sourceMaps: false,
});
```

```python
api = anvil.aws.WebFunction("api", entry="services/api/server",
                            environment={"ORDERS_TABLE": orders.name})
orders.grant_read_write(api)
```

**Docs must state:**
- module-level state is shared by concurrent requests (a data-leak trap when porting from event
  Lambdas);
- the server must listen within 10 s;
- SIGTERM leaves ≤1 s;
- there are no WebSockets;
- RDS in a VPC isn't supported yet;
- one role per server, so split by trust boundary.

### 5.2 `assets` (**deferred**: not in v1; decisions so far kept for later)

Static files go to S3, routed through CloudFront next to the server, reusing the site code
(bucket, S3 OAC, bucket policy, `StaticRootBehaviors`, security headers on every behavior).
Cases: an Express site with `public/`, or a single-page app plus an API in one.

v1 ships the server only. When `assets` comes back, these decisions stand:
- **A1 (approved): upload mechanism is the `SiteAssets` sync resource**, built in this plan
  ([site-asset-sync.md](../site-asset-sync/design.md)). One custom resource per asset folder compares a
  manifest of file hashes, uploads only added or changed files (16 in parallel) with one state
  save, and issues one targeted CloudFront invalidation for changed non-hashed files.
  `WebFunction` starts on it, so there's no migration. `SvelteKitSite` adopts it when it moves to
  Web Functions. Roughly 1–2 s for 40 changed files, against 15–20 s with per-file resources.
- **A2 (approved): input shape** is `assets: { dir, … }`, an object so every SDK stays clean,
  with `dir` required and relative to the project root. A file's URL is its path inside `dir`.
  Each top-level entry gets its own CloudFront route to S3 via `StaticRootBehaviors`, capped at
  20 with a preview warning listing the extras, which fall through to the server. Everything else
  goes to the server. S3 wins on overlapping names, so the docs say to keep static files and
  server routes under different top-level names. No URL-prefix option: nest files in `dir`
  instead.
- **A3 (approved): cache headers and going live.**
  - Folders listed in `immutable` (default empty, Vite preset `["assets/"]`) get
    `public, max-age=31536000, immutable`. Everything else gets the existing
    `max-age=0, s-maxage=86400, stale-while-revalidate=8640`, so browsers recheck on every load.
  - `SiteAssets` invalidates only the fixed-name files that changed, switching to a single `/*`
    when more than 15 changed. The deploy doesn't wait for the invalidation to finish.
  - No auto-detection: a wrongly-immutable file is stuck in browsers for a year. Preview suggests
    folders whose files all look content-hashed, and warns when a file under an immutable prefix
    changes content while keeping its name.
- **Still open:** A4, the SPA fallback (proposed: `spa: { serverPaths }`, with unlisted
  extension-less paths serving `index.html`); A5, who builds the assets folder; A6, old hashed
  files after a deploy.

## 6. Later, not in this plan: React framework component

To be decided when that work starts. What is known now:

| | TanStack Start | React Router v7 |
|---|---|---|
| Node server | Through the **Nitro** Vite plugin: `node .output/server/index.mjs` (the officially recommended Node path) | `createRequestListener` from `@react-router/node` (since 7.0) wrapped in `node:http` |
| Dependencies | Nitro traces and copies them into `.output` (to confirm against a real build) | `build/server/index.js` imports packages at runtime, so `npm ci --omit=dev` is needed in packaging (to confirm) |
| Port | Nitro reads `PORT`/`HOST`, the same prelude idea as a 3-line `index.js` (to confirm env names) | Anvil's `index.js` passes the endpoint to `listen` |
| Static | `.output/public` → S3 | `build/client` → S3, immutable prefix `assets/` |
| Downloads/week | 15.8M | 4.6M |

Both reuse `WebFunctionOrigin` + `StaticOrigin` + `Hosting`. The only new code is
`provider/sites/<fw>/build.go` and the packaging function, following
`adding-a-site-framework.md` (including the import check).

## 7. SvelteKit on Web Functions (built 2026-12-05, undeployed)

`SvelteKitSite.compute: "event" | "web"`, default `"event"`. `"web"` swaps the Function URL
server for `WebFunctionOrigin`: packaging drops `run.sh` and the LWA env for an `index.js` that
sets `PORT` and dynamically imports adapter-node's `index.js` (renamed `sveltekit.js` in the
zip), plus `{"type":"module"}`. The zip is deterministic (`.anvil/build/<name>-server.zip`), so
an unchanged site makes no new revision. SvelteKitSite is now a grant target in both modes
(`roleArn` output; TS/Python grant companions, Go `SvelteKitSiteTarget`).

- **Code:** `provider/aws/sveltekitsite/server.go` (`newEventServer`, unchanged resources and
  names; `newWebServer`), `web.go` (compute check, packaging). Tests cover both modes against a
  fake adapter-node build, the zip, and the wrapper setting `PORT`.
- **Protection under `"web"`:** `oac` (default) or `none`. An explicit `edge-oac` is an error that
  points at `oac`. Not needed: CloudFront signs Web Function requests itself.
- **Switching an existing site** (checked by previewing anvil-fe's real state, read-only):
  component, static bucket, bucket policy, distribution (updated in place: origin and OAC),
  certificate, DNS and origin protection are kept. Replaced: the event Lambda, Function URL,
  its permissions and role, the Lambda OAC, and the edge signer (Lambda@Edge replica deletion
  makes that deploy slower). Created: everything in §3.2. **One-time risk:** the distribution
  points at the endpoint before the resource policy exists (the policy needs the distribution
  ARN), so edges that pick up the new origin return 403 until the policy lands. Deploy the
  switch off-peak.
- **TS/Python/Go SDKs had to move to pulumi-aws ≥ 7.55.0 too** (`provider/base-schema.json`,
  `sdk/go/anvil/go.mod`, `anvil init` templates). An app with `providers: { aws }` creates an
  explicit provider at the SDK's version, which before this lacked `aws:lambdaweb/*`.
- The default flips to `"web"` when Web Functions reach the regions Anvil users deploy to;
  Sydney stacks (anvil-fe) stay on `"event"` until then.

## 8. Out of scope (with the reason)

| Item | Why / when |
|---|---|
| Next.js | Owner's call. Image optimizer, ISR and middleware need significant infra. |
| VPC databases (RDS) | Network connector isn't in pulumi-aws. Revisit when it lands (or use aws-native for that one resource). |
| WebSockets | Platform strips `Upgrade` |
| MultiRegion / PerRegion endpoints | Needs `sigv4a` OAC, `Disabled` deploys, and log groups per Region. Later. |
| Canary deploys, weighted traffic, `anvil rollback` | Owned by a separate release platform (D7), not Anvil |
| Native module `install` input | D4d follow-up |
| `assets` and the `SiteAssets` sync resource | Deferred to after v1 works (§5.2) |
| Direct IAM calls into a WebFunction (`grantInvoke`, internal-only services) | Considered, no use case: shared modules cover job-to-API reuse, and other callers go through CloudFront. Not planned. |
| KMS CMK for env/code | Follow-up input; AWS-owned encryption by default |

### D8. Crash safety: a local boot check in the CLI (**approved**)

Lambda doesn't health-check a revision before `LatestRevision` routes to it (§9a). A revision
that crashes on startup takes all traffic and returns 502. So `anvil deploy` starts the bundle
locally after building it and before uploading anything.

**How the check works**

1. Run `node index.js` from the bundle output dir. That is the exact code that gets zipped, with
   the prelude, banner and `files`.
2. Set `AWS_LAMBDA_HTTP_ENDPOINT=127.0.0.1:<free port>`. The rest of the env comes from the
   user's shell. Component `environment` values aren't passed: they may be Outputs and secrets.
3. **Pass:** a TCP connect to the port succeeds within 10 s, which is the platform's own startup
   limit. The HTTP status isn't checked, because apps have no common health route.
4. **Fail:** the process exits before it listens, or 10 s pass. The deploy stops before the
   upload, and the error shows the last 20 lines of stderr and how to opt out.
5. Then SIGTERM, and SIGKILL after 1 s.
6. It runs alongside zipping and hashing, so it adds little wall time. It is **skipped on a
   build-cache hit** whose last check passed, so a no-change deploy pays nothing.
7. If the local Node major isn't 24, the CLI prints a one-line warning and still runs the check.

**Opt-out:** `bootCheck: false` on the component, for apps that can't start outside AWS.

**Caught:** a bad import, a syntax error, an ESM/CJS mismatch, a missing native module or file,
and throwing top-level code.

**Not caught:** crashes that only happen in AWS (a missing env var or secret, IAM errors at
startup). Recovery for those is a redeploy (~10 s). In-AWS verification belongs to the release
platform (D7).

Scenarios:

- *A dependency bumped to an ESM-only version breaks a `cjs` bundle:* it fails locally in about
  1 s, nothing is uploaded, and the old revision keeps serving.
- *The app connects to a VPC-only database at startup and exits on failure:* the check fails
  locally. The user sets `bootCheck: false` (better: connect lazily, which the docs recommend).
- *A required `STRIPE_KEY` is missing in the stage:* the check passes, because the local shell
  has it or the app reads it lazily. Production then 502s until a redeploy. This case is
  documented as not covered.

## 9. Build order and exit criteria

| Step | Work | Done when |
|---|---|---|
| 0 | pulumi-aws SDK v7.23.0 → v7.55.0 | Unit tests pass. Preview of each component's test app shows no unexpected diffs. |
| 1 | Additive shared-code changes (§3.1): optional S3 origin and server-origin parameters in `BuildCloudFrontArgs`, protection modes parameterized, Lambda OAC/edge signer only on the Function URL path | SvelteKitSite unit tests pass unchanged, and a SvelteKit test app still deploys and serves |
| 2 | **Spike** (throwaway Pulumi program in ap-northeast-1): function, revision, endpoint, OAC, policy, distribution, custom cache policy | Answers §1's unverified list: whether a revision keeps reading its S3 version (decides whether old code versions can expire), revision delete under `LatestRevision`, function delete with retained revisions, body size >6 MB POST, `/ping`, `Authorization` on GET through both `CachingDisabled`+`AllViewerExceptHostHeader` and the D3 policy, binding all interfaces on the given port accepted (decides whether the prelude sets `HOST`), direct endpoint hit → 403 (anonymous **and** admin-signed, D2 Deny) while CloudFront succeeds, transient 403 window length, cold-start time with and without source maps, push-to-live time for a code-only deploy, a revision that crashes on startup never takes traffic and the deploy fails |
| 3 | `WebFunctionOrigin` with unit tests on generated args | Spike findings encoded. Tests cover `oac` and `none`, and policy, OAC and cache-policy wiring. |
| 4 | CLI: manifest type; ESM/CJS bundle with port prelude, source maps and `files`; native-module detection; metafile + lockfile cache key; deterministic zip | Hono/Express/Fastify fixtures bundle and start locally with `AWS_LAMBDA_HTTP_ENDPOINT` set. Identical inputs give a byte-identical zip. An import from outside the entry folder triggers a rebuild. The boot check (D8) fails a fixture that throws at startup, before upload, and is skipped on a cache hit. |
| 5 | `WebFunction` component, schema, SDKs, grant target config | `MissingHostingInputs` test. Grants generate for TS and Python. |
| 6 | Docs (anvil-fe component docs layout) | Includes the shared-state, 10 s startup, SIGTERM, no-WebSocket, no-VPC and split-by-trust-boundary notes |

**Status (2026-12-05), branch `web-function-sdk-bump`, not deployed:** steps 0, 1, 3, 4 and 5
are built, with unit tests passing. The test app (`~/Desktop/testWebFunction`, Hono + a DynamoDB
grant) previews cleanly with every resource in §3.2 plus the grant policy. Its real build bundles
to about 50 KB in under 100 ms, passes the boot check, and the next build is a cache hit. Step 6
(anvil-fe docs) and the owner's test deploy remain.

**Deploy checklist (for the owner's own test deploy in ap-northeast-1, after step 5):** GET/POST through CloudFront; POST with a >1 MB body; GET with
`Authorization: Bearer` reaching the app; direct endpoint call → 403; WAF rule blocks a test
pattern; code change redeploy (new revision, no failed requests under a small load loop);
env-only change makes a new revision; the grant works (read table) and a non-granted table is
denied; log groups have retention; `anvil destroy` removes everything with no orphaned revisions
or log groups.

## 9a. Spike results (2026-12-04, ap-northeast-1, pulumi-aws v7.55.0)

A throwaway Pulumi YAML program: code bucket, zip, role, function, revision, `HomeRegion`/`IamAuth`
endpoint, OAC, distribution and resource policy. It was destroyed afterwards.

| Question | Result |
|---|---|
| `Authorization` on GET, `CachingDisabled` + `AllViewerExceptHostHeader` | **Arrives.** D3 simplified to the managed policy. The custom 0/0/1 s policy also works. |
| `AWS_LAMBDA_HTTP_ENDPOINT` | `0.0.0.0:3000`. Listening on all interfaces is what Lambda expects, so the prelude sets only `PORT`. |
| `/ping` reserved? | No, it reaches the app |
| Transient 403 after first deploy | None seen: 200 within 2 s of the distribution being deployed |
| Direct endpoint, anonymous | 403 |
| Direct endpoint, admin-signed, Allow-only policy | **200** (the D2 gap is real) |
| Direct endpoint, admin-signed, with the D2 Deny | **403** immediately, and CloudFront stays 200. D2 validated. |
| POST bodies via CloudFront | 2.6 MB, 10.7 MB, 22 MB all fine (no edge signer) |
| Code bucket access | The revision create fails unless the bucket policy lets `lambda.amazonaws.com` read the object (§3.2 row 1). Each failure costs about 136 s of retries. |
| Does a revision keep reading its S3 version? | **No, it copies at creation.** After every S3 version was deleted, a new endpoint on the old revision still served it. Old code versions can expire. |
| Revision create / endpoint create / new distribution | ~7 s / ~4 s / ~190 s |
| **Code-only deploy, push to live** | `pulumi up` 8–9 s; the new version served ~9 s from start; **0 failed requests out of 45** under a load loop |
| Replacing the routed revision under `LatestRevision` (no retain) | Succeeds. Pulumi creates the new revision, the endpoint moves, and the old one deletes with no conflict. |
| `RetainOnDelete` on the revision | Works once the flag is in state: the old revision stays (state Active, weight 0). |
| **Revision that exits on startup** | **Becomes Active, takes 100% of traffic, and every request returns 502.** `pulumi up` succeeds. Recovery is a redeploy (~10 s). See D8. |
| Destroy with a retained revision present | Function delete succeeds and takes the retained revisions with it. Lambda's **default log groups are orphaned** (no retention, left after destroy), which is one more reason for Anvil-owned log groups (§3.2 row 4). |
| Cold start with and without source maps | Not measured. Deferred to the owner's test deploy with a real bundle. |

## 10. Risks

| Risk | Mitigation |
|---|---|
| The SDK bump breaks unrelated components | Step 0 alone, preview every component |
| Refactor changes SvelteKit resources | Zero-diff exit criterion and aliases |
| Revision/function deletion semantics differ from the docs | Step 2 spike before any component code |
| A new service, with provider resources only weeks old | Pin the plugin version. Keep `hatch` on every resource for escape hatches. |
| Users port event-Lambda code with module-level request state | Prominent docs warning. Possibly a lint later. |

## Sources

- AWS Lambda: [Web Functions configuration](https://docs.aws.amazon.com/lambda/latest/dg/web-functions-configuration.html), [quotas](https://docs.aws.amazon.com/lambda/latest/dg/gettingstarted-limits.html), [revisions](https://docs.aws.amazon.com/lambda/latest/dg/web-functions-revisions.html), [deployment](https://docs.aws.amazon.com/lambda/latest/dg/web-functions-deployment.html), [Node.js](https://docs.aws.amazon.com/lambda/latest/dg/web-functions-nodejs.html), [logging](https://docs.aws.amazon.com/lambda/latest/dg/web-functions-logging.html), [endpoint access control](https://docs.aws.amazon.com/lambda/latest/dg/web-functions-endpoint-access-control.html)
- CloudFront: [Lambda Web Function origin OAC](https://docs.aws.amazon.com/AmazonCloudFront/latest/DeveloperGuide/private-content-restricting-access-to-lambda-web.html), [custom origin request behavior](https://docs.aws.amazon.com/AmazonCloudFront/latest/DeveloperGuide/RequestAndResponseBehaviorCustomOrigin.html), [managed cache policies](https://docs.aws.amazon.com/AmazonCloudFront/latest/DeveloperGuide/using-managed-cache-policies.html)
- Terraform: [CHANGELOG 6.72.0](https://github.com/hashicorp/terraform-provider-aws/blob/main/CHANGELOG.md), [#50452](https://github.com/hashicorp/terraform-provider-aws/pull/50452), [#50980](https://github.com/hashicorp/terraform-provider-aws/issues/50980)
- Frameworks: [TanStack Start hosting](https://tanstack.com/start/latest/docs/framework/react/guide/hosting), [React Router deploying](https://reactrouter.com/start/framework/deploying), [`@react-router/node` source](https://github.com/remix-run/react-router/blob/main/packages/react-router-node/index.ts)
