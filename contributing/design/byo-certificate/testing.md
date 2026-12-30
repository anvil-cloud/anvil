# Bring your own certificate — test report

Design: [`design.md`](design.md). How to test:
[`contributing/testing.md`](../../testing.md).

**Date:** 2026-12-30
**Branch:** `feat/byo-certificate`
**Region:** ap-southeast-2 (certificates in us-east-1)
**Test app:** `~/Desktop/testForwardRef` (TypeScript): a `Certificate` and a
SvelteKit site

> **Not deployed to AWS yet.** This covers previews on a real account, runs
> against a fake local AWS, one offline run, and unit tests. The deploy phases
> in the design doc are still to do (section 6).

Legend: ✅ pass · ⚠️ fixed, not verified by a deploy · ⏭ not run

---

## 1. Scope

- picking a certificate for the account, and refusing a wrong one
- which resources and DNS records a preview plans
- moving a live site to its own certificate without touching DNS (offline)

## 2. How it was run

| Round | What | Where |
|---|---|---|
| 1 | Previews with good, wrong and unreadable certificates | Real provider, fake local AWS |
| 2 | A live site switched to `certificateArn` | Local Pulumi stack, invalid credentials |
| 3 | Previews of the test app | Real AWS account, local state |
| 4 | Round 3 again, after the code was split into one file per job | Real AWS account, local state |

## 3. Results

### Previews on a real account

| Case | Expected | Result | Evidence |
|---|---|---|---|
| `Certificate` on Route53, and a site using its `arn` | Finds the zone; plans one validation record and none for the site | ✅ | `ValidationRecord` is the only DNS resource planned |
| Site with a real certificate for another domain | Fails, naming the address | ✅ | `certificateArn.nonprod doesn't cover app.<stage>.<domain>; it covers <other domain>` |
| Account afterwards | Nothing created | ✅ | After round 3: no new state bucket, certificate or DNS record |
| Same plan after the file split | No change | ✅ | Same resources; only SvelteKit's hashed file names differ |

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

## 5. Known issues and gaps

- A refused certificate prints a clear message, then a long Node stack trace.
- A certificate created in the same deploy has no ARN at preview, so it's checked
  during the deploy, before CloudFront is created.
- `HttpApi` looks up the Route53 zone by the full domain, so automatic DNS looks
  broken without `zoneId`. It was like this before; read from the code, not
  tested.

## 6. Not tested

Everything that needs a deploy. The cases are in the
[design doc](design.md#testing).

| What | Why it matters |
|---|---|
| ⏭ Certificate issued, attached to CloudFront, site answers over HTTPS | The main path |
| ⏭ CloudFront refusing another account's certificate | The account check assumes it |
| ⏭ Live-site switch on real Route53 and Cloudflare records | Must not cause downtime |
| ⏭ 🔒 Roles denied Route53 and `RequestCertificate`, checked in CloudTrail | The point of the feature |
| ⏭ 🔒 `addOnly` with the documented policy | The policy hasn't been used against Route53 |
| ⏭ Changing `domains`, and destroying a certificate | Should keep the old certificate and list it |
| ⏭ Cloudflare; `roleArn` for DNS in another account | Unit tests only, or none |
| ⏭ `HttpApi` and `CognitoUserPool` checks | Unit tests only |

## 7. Unit tests

| File | Covers |
|---|---|
| `provider/internal/cert/*_test.go` | Reading ARNs, picking by account, wildcard coverage, every error and warning |
| `provider/internal/dnsrecord/ensure_test.go` | Add, reuse, refuse a different value; no DNS calls at preview |
| `provider/internal/awssite/{hostname,dnszone,keep_dns}_test.go` | Hostnames per stage, provider choice, what the CLI is told to keep |
| `provider/aws/certificate/*_test.go` | Kept on delete, default region, apex and wildcard sharing a record, manual DNS, input errors |
| `provider/aws/webfunction/certificate_test.go` | 🔒 Own certificate creates no ACM or DNS resources; a provider adds only site records; `addOnly` on every record; no change without `certificateArn` |
| `provider/internal/apigateway/certificate_test.go`, `provider/aws/cognitoUserPool/certificate_test.go` | The checks on `HttpApi` and `CognitoUserPool` |
| `cmd/anvil/cmd/keep_dns_test.go` | Marking records in state, sites that couldn't be read, messages |

## 8. Cleanup

Nothing to clean up: nothing was created on AWS.
