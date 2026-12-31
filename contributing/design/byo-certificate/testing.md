# Bring your own certificate — test report

Design: [`design.md`](design.md). How to test:
[`contributing/testing.md`](../../testing.md).

**Date:** 2026-12-30
**Branch:** `feat/byo-certificate`
**Region:** ap-southeast-2 (certificates in us-east-1)
**Test app:** five small TypeScript apps, one stage each: certificates, a site, a
"live" site, an `addOnly` site and an HTTP API, on a Route53 domain (shown here as
`example.com`)

> **Deployed to AWS and destroyed.** The main path, the live-site switch and
> destroy all pass. Still to do: deploying with restricted IAM roles, Cloudflare,
> and a second AWS account (section 6).

Everything below was run against real AWS unless marked otherwise.

Legend: ✅ pass · ⚠️ fixed, not verified by a deploy · ⏭ not run

---

## 1. Scope

- creating certificates, and using them on a site and an API
- refusing a wrong certificate
- moving a live site between certificates without downtime
- what destroy keeps

## 2. How it was run

| Round | What | Where |
|---|---|---|
| 1 | Good, wrong and unreadable certificates; a live-site switch | Fake local AWS; offline |
| 2 | Previews, before and after the code was split into one file per job | Real AWS |
| 3 | Deploys, changes and destroys, as an administrator | Real AWS, Pulumi state kept locally |
| 4 | Bugs 4 and 5 re-run after their fixes | Fake local AWS, with the state saved in round 3 |

## 3. Results

### Phase 1 — Baseline

| Case | Expected | Result | Evidence |
|---|---|---|---|
| `Certificate` with three names, one a wildcard | One certificate in us-east-1, issued | ✅ | `ISSUED` in 45 s |
| `Certificate` with `region: 'ap-southeast-2'` | Issued there | ✅ | `ISSUED` |
| Two certificates for one name, in different apps | Share one validation record | ✅ | Both `ISSUED`, one record |
| `SvelteKitSite` with `certificateArn`, no `dns` | No certificate or DNS record created | ✅ | None in the zone after the deploy |
| Add the CNAME to `cloudFrontDomain` by hand | Site answers over HTTPS | ✅ | `200`, valid certificate |
| `certificateArn` and `dns.route53.addOnly` together | Only the site's A and AAAA records are added | ✅ | `200` over HTTPS |
| `HttpApi` with its own certificate and `dns: false` | `apiGatewayDomainTarget` is set; the API answers once DNS points at it | ✅ | `200` over HTTPS |
| Redeploy, no changes | No diff | ✅ | `Certificate`, `HttpApi`: no changes. Sites: only SvelteKit's rebuilt files |

### Phase 2 — Refused certificates (preview)

| Case | Expected | Result | Message shown |
|---|---|---|---|
| Certificate in another region | Fails | ✅ | `is in ap-southeast-2, but CloudFront only uses certificates from us-east-1` |
| 🔒 Only another account's ARN | Fails | ✅ | `has no certificate for account …` |
| 🔒 Empty list | Fails; nothing issued | ✅ | `has no certificate for account …` |
| Two for this account | Fails | ✅ | `has two certificates for account …; keep one` |
| Doesn't cover the address | Fails | ✅ | `doesn't cover app.<stage>.example.com; it covers …` |
| `HttpApi` certificate in another region | Fails | ✅ | `the API is in ap-southeast-2 and needs a certificate from there` |

### Phase 3 — Changes on a live site

The sites were requested about every 1.7 s throughout: 503 requests, none failed.

| Case | Expected | Result | Evidence |
|---|---|---|---|
| Anvil's certificate to `certificateArn` | Site stays up; records kept and listed; old certificate deleted | ✅ | New certificate served; the three records still there |
| Change `domains` on a certificate in use | New ARN; old one keeps serving; both named | ✅ | Both `ISSUED`; warning gives both ARNs |
| Swap the new ARN into the site | Site stays up | ✅ | Old certificate no longer in use |
| Move back to an Anvil certificate | Refused, as the kept records exist | ✅ | Site stayed up. Now refused at preview (bug 5) |

### Phase 4 — Destroy

| Case | Expected | Result | Evidence |
|---|---|---|---|
| Destroy `Certificate` while sites use it | Certificates and records kept and listed; sites stay up | ✅ | Still in ACM; no failed requests |
| Destroy the `addOnly` site | Its records stay and are listed | ✅ | A and AAAA still in Route53 |
| Destroy a site using `certificateArn` | Certificate untouched | ✅ | Still in ACM |
| Destroy the `HttpApi` | Certificate untouched | ✅ | Still in ACM |

### Refused certificates (fake local AWS)

| Case | Expected | Result |
|---|---|---|
| Good certificate | Previews | ✅ |
| No certificate for the deploy account | Fails, naming the account | ✅ |
| Certificate outside us-east-1 | Fails | ✅ |
| Certificate doesn't cover the site's address | Fails | ✅ |
| 🔒 Not allowed to read the certificate | Warns, continues | ✅ |

### Live-site switch (offline)

| Case | Expected | Result |
|---|---|---|
| 🔒 Site moves to `certificateArn` with no DNS access | Records listed and dropped from state; the DNS provider is never called | ✅ |

## 4. Bugs found and fixed

| # | Bug | Fix | Verified |
|---|---|---|---|
| 1 | If the CLI couldn't work out which sites were switching, a deploy could have deleted a live site's DNS records | That site now fails instead | ⚠️ unit tests only |
| 2 | Preview listed the internal validation record as one of the user's components | Hidden, like other internal resources | ✅ preview |
| 3 | Errors had Pulumi's "awaiting input property" text in front | Removed | ✅ unit test and preview |
| 4 | Records and certificates that are kept were listed as "deleted" | Listed as "kept" | ✅ round 4: switch preview and `Certificate` destroy |
| 5 | Moving back to an Anvil certificate was only refused after CloudFront had changed, about 3 minutes in | Refused at preview. The domain step now runs before the server and files, so a refused deploy changes nothing | ✅ round 4: preview and deploy; no AWS call that changes anything |

## 5. Known issues and gaps

- Changing `domains` names the old certificate once. A later destroy lists only
  the current one.
- A failed deploy prints a clear message, then a long Node stack trace.
- A certificate created in the same deploy has no ARN at preview, so it's checked
  during the deploy, before CloudFront is created.
- Destroying a site leaves its Lambda's log group. Not part of this change.
- `HttpApi` looks up the Route53 zone by the full domain, so automatic DNS looks
  broken without `zoneId`. It was like this before; read from the code, not
  tested.

## 6. Not tested

| What | Why |
|---|---|
| ⏭ 🔒 Roles denied Route53 and `RequestCertificate` | Needs test IAM roles. Every deploy here ran as an administrator |
| ⏭ 🔒 `addOnly` with the documented CREATE-only policy | Same |
| ⏭ 🔒 CloudTrail showing no Route53 calls during the switch | An organisation policy blocks reading it. The offline run shows it |
| ⏭ CloudFront refusing another account's certificate | Needs a second account. The account check assumes it |
| ⏭ `roleArn` for DNS in another account | Needs a second account |
| ⏭ Cloudflare | Needs a token and a Cloudflare zone |
| ⏭ `WebFunction` deploy | Unit tests only; shares the site code tested here |
| ⏭ `CognitoUserPool` | Unit tests only |
| ⏭ Prod stages: apex and `www` | Unit tests only |

## 7. Unit tests

| File | Covers |
|---|---|
| `provider/internal/cert/*_test.go` | Reading ARNs, picking by account, wildcard coverage, every error and warning |
| `provider/internal/dnsrecord/*_test.go` | Add, reuse, refuse a different value; no DNS calls at preview |
| `provider/internal/awssite/{hostname,dnszone,existing_records,keep_dns}_test.go` | Hostnames per stage, provider choice, refusing names that already have records, what the CLI is told to keep |
| `provider/aws/certificate/*_test.go` | Kept on delete, default region, apex and wildcard sharing a record, manual DNS, input errors |
| `provider/aws/webfunction/certificate_test.go` | 🔒 Own certificate creates no ACM or DNS resources; a provider adds only site records; `addOnly` on every record; no change without `certificateArn` |
| `provider/internal/apigateway/certificate_test.go`, `provider/aws/cognitoUserPool/certificate_test.go` | The checks on `HttpApi` and `CognitoUserPool` |
| `cmd/anvil/cmd/keep_dns_test.go` | Marking records in state, listing the ones a stage manages, sites that couldn't be read, "kept" and the messages |

## 8. Cleanup

Everything destroyed: yes. The certificates, DNS records and log groups that
destroy leaves behind were deleted by hand, and the account's buckets,
certificates, records, distributions, functions, roles and log groups match a list
taken before the tests.
