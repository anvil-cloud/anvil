# Bring your own certificate

**Status:** Built and tested on AWS, except restricted roles, Cloudflare and a
second account; see [`testing.md`](testing.md).
**Author:** Damien Pace · **PR:** [#175](https://github.com/anvil-cloud/anvil/pull/175)
**Builds on:** [Site domains and DNS](../site-domains/design.md)

---

## Proposal

**What it is:** pass Anvil an existing ACM certificate ARN instead of having it
issue one, so an app's CI/CD pipeline needs no Route53 or Cloudflare access. A
standalone certificate component lets a platform pipeline create that
certificate.

**Who it's for:** teams whose DNS is owned by another team, account or
provider, and teams that already have a certificate.

**Example**

```ts
// Platform pipeline: the only one with DNS access
const cert = new anvil.aws.Certificate('app-cert', {
  domains: ['app.example.com'],
  dns: { route53: {} },
});

// App pipeline: no DNS access
new anvil.aws.SvelteKitSite('web', {
  path: 'web',
  domain: 'app.example.com',
  certificateArn: { prod: ['arn:aws:acm:us-east-1:111111111111:certificate/…'] },
});
```

### Requirements

1. An optional certificate ARN: used when passed, otherwise Anvil issues one as
   it does today.
2. The certificate and the site's DNS records are handled separately. With an
   ARN, Anvil writes no DNS by default.
3. The CloudFront domain is an output, so users can point DNS at it.
4. A certificate for CloudFront outside us-east-1 fails early.
5. A standalone certificate component for platform pipelines.

Out of scope: the load balancer. Anvil has no load balancer component yet; it
will reuse the same input and checks, with its own region instead of us-east-1.

---

## What exists today

| Component | Bring a certificate? | DNS access without Anvil writing records |
|---|---|---|
| `SvelteKitSite`, `WebFunction` | No | `dns.manual: true`. Anvil still issues the certificate, and the first deploy waits until someone adds the validation record |
| `HttpApi` | `domain.certificateArn`, not checked | Also needs `domain.dns: false`; with only the ARN, Anvil still writes a Route53 alias |
| `CognitoUserPool` | `hostedUi.acmCertificateArn`, required for a custom domain, region not checked | Never writes DNS; outputs `cloudFrontDomain` |

Gaps found on the way:

- `HttpApi` with `dns: false` doesn't output the name to point DNS at. The code
  comments promise `ApiGatewayDomainTarget`, but it isn't an output.
- `HttpApi` looks up the Route53 zone by the full domain (`api.example.com`),
  not the zone (`example.com`), so it looks like the lookup misses unless
  `zoneId` is set. Read from the code, not tested.
- `domain.go` says ACM validation records are unique to the certificate. They
  are unique to the account and domain (below), so two certificates for one
  name share a record, and deleting one stack's record stops the other
  certificate renewing.

---

## Research summary

- **Region:** CloudFront only takes ACM certificates from us-east-1
  ([source](https://docs.aws.amazon.com/AmazonCloudFront/latest/DeveloperGuide/cnames-and-https-requirements.html)).
  Certificates are regional and can't be copied between regions
  ([source](https://docs.aws.amazon.com/acm/latest/userguide/acm-overview.html)).
- **Account:** an ARN names its account, so preview can compare it with the
  deploy account. To confirm in testing: CloudFront refusing a certificate from
  another account. If so, the platform pipeline creates one certificate **in
  each app account**, not one centrally.
- **Coverage:** every CloudFront hostname must match the certificate exactly or
  through a wildcard at the same level
  ([source](https://docs.aws.amazon.com/AmazonCloudFront/latest/DeveloperGuide/cnames-and-https-requirements.html)).
  A wildcard covers one level and not the apex
  ([source](https://docs.aws.amazon.com/acm/latest/userguide/acm-concepts.html)).
- **Validation records:** the record is tied to the AWS account and domain name.
  One record serves several certificates for that name, in any region
  ([source](https://aws.amazon.com/certificate-manager/faqs/)).
- **Renewal:** automatic for DNS-validated certificates while they're in use and
  the record stays in place
  ([source](https://docs.aws.amazon.com/acm/latest/userguide/dns-validation.html)).
  Imported certificates aren't renewed
  ([source](https://docs.aws.amazon.com/acm/latest/userguide/import-certificate.html)).
- **Permissions:** `acm:DescribeCertificate` can be limited to one certificate
  ([source](https://docs.aws.amazon.com/service-authorization/latest/reference/list_awscertificatemanager.html)).
  Pulumi's certificate lookup searches by domain, not ARN, so reading a given
  ARN needs a direct call through the AWS SDK.

### What Anvil's hostnames need

Non-prod stages insert the stage name above the zone, and prod pairs the apex
with `www`, so one certificate often doesn't fit every stage:

| `domain` | Prod serves | Stage `dev` serves | Does `*.example.com` cover it? |
|---|---|---|---|
| `app.example.com` | `app.example.com` | `app.dev.example.com` | Prod only |
| `example.com` | `example.com`, `www.example.com` | `dev.example.com` | `dev` and `www`, not the apex |
| `www.example.com` | `www.example.com`, `example.com` | `www.dev.example.com` | `www` only |

---

## Settled by the house rules

- The ARNs in `certificateArn` are plain values that also accept another resource's output,
  like `waf.arn`.
- The CloudFront domain output is `cloudFrontDomain`, the name `CognitoUserPool`
  already uses.
- The certificate component takes the same `dns` providers as a site, for the
  validation record only. It never changes or deletes records, so it always works
  with an add-only role and has no `addOnly` setting.
- Mistakes fail at preview with the fix in the message: wrong region, wrong
  account, not issued, hostname not covered.
- An imported or expiring certificate gets a warning, as ACM won't renew it.

## Decisions

### A certificate and a DNS provider together

**Decision:** allowed. With `certificateArn`, Anvil writes no DNS and looks up no
zone unless a provider is set. With one set, it uses the certificate and adds
only the site's own records, never validation records.

```ts
certificateArn: { prod: ['arn:…'] }                                    // no DNS access
certificateArn: { prod: ['arn:…'] }, dns: { route53: { addOnly: true } } // adds the site's records
```

**Options considered**

- **A. Allow it (chosen).** Works for a company wildcard certificate where Anvil
  may still edit DNS, and for Cloudflare `originProtection`, which needs Anvil to
  add a rule.
- **B. Block it.** A certificate would always mean no DNS access, but those users
  would manage every site record by hand.

**Why:** the certificate and the records are separate concerns. The safe
behaviour is the default, and DNS access only comes from a setting that says so.

### Add-only Route53 (`addOnly`)

**Decision:** an opt-in setting, off by default. Anvil then only adds records,
never changes or deletes them, so the pipeline's role can be limited to
`CREATE`.

```ts
dns: { route53: { addOnly: true } }
```

- **Destroy** leaves the records in Route53 and warns with the list to delete by
  hand.
- **An existing validation record** with the same value is reused, not an error:
  ACM gives the same record each time for one account and domain. Today's
  "create or overwrite" for that record becomes create-only.
- **An existing site record** still fails the deploy. After a destroy, the old
  records must be deleted before deploying again.
- **A change to a record** fails, naming the record to fix by hand: Anvil asks
  Route53 to create the new version, and Route53 refuses because it exists.
- **Route53 refusing a change** without `addOnly` gets an error that suggests it.

**Options considered**

- **A. Opt-in (chosen).** Destroy and redeploy keep working for everyone else.
- **B. On by default.** Every destroy leaves records behind and redeploys fail
  until they're deleted. It adds no protection by itself.

**Why:** the protection comes from the IAM policy, not the setting, so a default
would give most users the downsides without the security. It suits prod, which is
rarely destroyed. Leftover records are acceptable for now, with a warning.

**Not offered for Cloudflare:** its tokens can't be limited to adding records
(see below), so the setting would suggest protection that isn't there.

### Checking the certificate

**Decision:** a certificate Anvil can see is wrong fails at preview. If the
pipeline isn't allowed to read it, Anvil warns and carries on.

| Check | Needs | Wrong | Can't tell |
|---|---|---|---|
| Region is us-east-1 | The ARN | Fails | — |
| Account is the deploy account | The ARN | Fails, if testing confirms CloudFront refuses it | — |
| Issued, and covers every hostname | `acm:DescribeCertificate` on the certificate | Fails | Warns, naming what wasn't checked and the permission to add |

An ARN that isn't known at preview is checked during the deploy, before
CloudFront is changed.

**Options considered**

- **A. Warn and carry on (chosen).** A good certificate always deploys. Without
  the permission, a wrong one is only caught partway through the deploy.
- **B. Stop.** Every mistake is caught at preview, but a missing read permission
  blocks a good certificate.

**Why:** the feature is for pipelines with as little access as possible. It isn't
a security risk: CloudFront refuses a certificate that doesn't cover the domain
([source](https://docs.aws.amazon.com/AmazonCloudFront/latest/DeveloperGuide/cnames-and-https-requirements.html)).

### Certificates per stage and account

**Decision:** `certificateArn` has a `prod` and a `nonprod` field, both optional,
each a list of ARNs. The stage's environment in `anvil.yaml` picks the field, as
it already picks the hostname. Anvil then uses the ARN whose account number
matches the account being deployed to.

```ts
certificateArn: {
  prod: ['arn:aws:acm:us-east-1:333333333333:certificate/ccc'],
  nonprod: [
    'arn:aws:acm:us-east-1:111111111111:certificate/aaa', // dev
    'arn:aws:acm:us-east-1:222222222222:certificate/bbb', // staging
  ],
},
```

| Case | What happens |
|---|---|
| Field not set for this environment | Anvil issues the certificate as it does today, and preview says so |
| Field set, no ARN for this account (or an empty list) | Preview fails, naming the account. Never falls back to issuing one |
| Two ARNs for this account | Preview fails and asks for one |
| An ARN isn't known until deploy | The match is made during the deploy, before CloudFront is changed |

**Options considered**

- **A. Lists matched by account (chosen).** A new stage in a known account needs no
  change; a new account is one more line. One certificate is still a list.
- **B. One ARN per field, chosen in code.** Explicit, but the stage names in the
  code have to be kept up to date.
- **C. One ARN, no fields.** Relies on checking the stage's name, which breaks when
  prod isn't called `prod`.
- **D. A list by stage name.** Needs a rule for stages that aren't listed.

**Why:** stages often have their own accounts, and each account needs its own
certificate. The account number is already in the ARN, so the match is exact, not
a guess. Chosen for now; revisit if it proves awkward in use.

### Switching a live site to a certificate ARN

**Decision:** when a site moves from an Anvil certificate to `certificateArn` with
no DNS provider, Anvil keeps the DNS records, stops managing them, and lists them
in a warning at preview and deploy.

- **Kept:** the site's records, and the old certificate's validation record, as
  the new certificate may need it to renew.
- **Deleted:** Anvil's old certificate, once CloudFront uses the new one.
- **Later destroy:** the kept records are left for the user to delete.
- **Switching back:** the kept site records must be deleted first, as Anvil never
  overwrites them. That means a short outage; the docs say so. A name that
  already has records this stage doesn't manage fails at preview, before anything
  changes. If DNS can't be read, the provider refuses it later instead.

**How:** before the deploy, the CLI marks the records "retain on delete" in
Pulumi's state. Pulumi then drops them without calling the DNS provider, so the
switch needs no DNS access. Checked offline with invalid credentials, and on
real Route53 records. Still to prove on Cloudflare.

The Cloudflare rule from `originProtection` is kept with them. Without it, a site
that only accepts requests carrying the secret header would answer 403.

The one deploy that switches still needs `acm:DeleteCertificate`, to remove the
old certificate.

**Options considered**

- **A. Keep and warn (chosen).** The site stays up. The warning can be missed.
- **B. Stop until confirmed.** Can't be missed, but blocks a switch that changes
  nothing for visitors.

**Why:** deleting the records would take a live site offline, or fail partway in a
pipeline without DNS access. Leftover records are the trade-off already accepted
for `addOnly`.

### Where `certificateArn` sits

**Decision:** at the top level, next to `domain`.

```ts
domain: 'app.example.com',
certificateArn: { prod: ['arn:…'], nonprod: ['arn:…'] },
```

**Options considered**

- **A. Next to `domain` (chosen).** `dns` stays only about records, so no `dns`
  block means Anvil leaves DNS alone.
- **B. Inside `dns`.** Groups the domain settings, but needs a `dns` block to say
  "don't touch my DNS".

**Why:** the certificate and the records are separate, and sites already keep
`domain` at the top level with only record settings in `dns`. A load balancer can
reuse the field.

### Certificate component: addresses

**Decision:** `domains` is a list of the exact addresses to cover, wildcards
included. The platform pipeline deploys the component once per account; the
certificate is created there, and `dns.route53.roleArn` puts the validation record
in the account that owns the DNS.

```ts
const cert = new anvil.aws.Certificate('app-cert', {
  domains: ['app.dev.example.com'],
  dns: { route53: { roleArn: networkDnsRole } },
});
```

All the addresses must be in one DNS zone; use one `Certificate` per zone.

ACM allows 10 names per certificate by default, up to 100 on request
([source](https://docs.aws.amazon.com/acm/latest/userguide/acm-limits.html)).

**Options considered**

- **A. An exact list (chosen).** Covers wildcards, and several stages in one
  account on one certificate.
- **B. One domain, stage added by Anvil.** Shorter, but only works when platform
  and app stages share names, and can't cover two stages in one account.

**Why:** the platform and app pipelines have separate stages, so Anvil would often
work out the wrong address. The site's preview names any address that's missing.

### Certificate component: changing the addresses

**Decision:** editing `domains` creates a new certificate automatically. The old
one is left in AWS, and preview and deploy warn.

The warning gives:

- the old ARN, which live sites still use
- the next step: put the new ARN in each site's `certificateArn` and deploy it
- that the old certificate can be deleted once nothing uses it

The new ARN is only known after the deploy, so preview says one is coming and the
deploy prints it.

**Validation records:** one account and domain always gets the same record, so the
old and new certificates share it. The component reuses a matching record instead
of failing, and leaves it in DNS when a certificate goes, or the other one would
stop renewing.

**Options considered**

- **A. New certificate automatically (chosen).** One edit, then swap the ARN. The
  old certificate has to be deleted by hand, and an accidental edit makes an
  unwanted certificate.
- **B. Block, and explain how to add a second certificate.** Nothing happens by
  accident and Anvil cleans up, but it takes more steps.

**Why:** the simpler path for a common change, and live sites aren't affected: they
keep the old certificate until their ARN is swapped. The house rules say Anvil
never replaces on its own; this is an exception, with a warning, because nothing in
use is removed.

**To confirm in testing:** ACM can't edit a certificate's names in place, and the
site stays up through the change.

### Certificate component: destroy

**Decision:** destroy never deletes a certificate. It leaves the certificate and its
validation record, and warns with the ARN and the record so they can be deleted by
hand.

```
⚠ Kept certificate app-cert (arn:aws:acm:…). Delete it in ACM if you no longer need it.
```

- Deploying again after a destroy creates a new certificate with a new ARN; the
  kept one isn't picked up.
- Kept certificates count towards ACM's quota
  ([source](https://docs.aws.amazon.com/acm/latest/userguide/acm-limits.html)).

**Options considered**

- **A. Always leave it (chosen).** One rule that matches changing the addresses, and
  an ARN someone has saved keeps working. Unused certificates are left to delete by
  hand.
- **B. Delete it if unused, otherwise keep it.** Cleans up, but could delete a
  certificate meant for a site that isn't deployed yet.

**Why:** the platform pipeline can't see every site that relies on a certificate, so
removing one is left to a person.

### Certificate component: region

**Decision:** an optional `region`, us-east-1 by default whatever region the
pipeline deploys to.

```ts
new anvil.aws.Certificate('site-cert', { domains: ['app.example.com'] });

new anvil.aws.Certificate('api-cert', {
  domains: ['api.example.com'],
  region: 'ap-southeast-2',
});
```

| Used by | Region |
|---|---|
| `SvelteKitSite`, `WebFunction` (CloudFront) | us-east-1, always |
| `HttpApi`, and a load balancer later | The same region as the resource ([source](https://aws.amazon.com/certificate-manager/faqs/)) |

**Options considered**

- **A. Default to us-east-1 (chosen).** Sites work with nothing to set. An API
  outside us-east-1 needs `region`, and the docs say so.
- **B. Always required.** No wrong region by omission, but every site has to know
  about us-east-1.
- **C. No setting.** Simpler, but can't make certificates for most APIs.

**Why:** sites are the main use, and us-east-1 is the only region that works for
them.

### `HttpApi` and `CognitoUserPool`

**Decision:** small fixes that break nothing, in the same PR.

| Component | Change |
|---|---|
| `HttpApi` | New output `apiGatewayDomainTarget`: the name to point DNS at |
| `HttpApi` | Checks `domain.certificateArn`: the API's own region, the deploy account, issued, covers `domain.name` |
| `CognitoUserPool` | Checks `hostedUi.acmCertificateArn`: us-east-1, the deploy account, issued, covers the domain |

Field names and shapes stay as they are, and `HttpApi` still needs `dns: false` to
leave DNS alone. The checks follow the same fail and warn rules as sites.

**Options considered**

- **A. Small fixes (chosen).** Bringing a certificate works for APIs without DNS
  access, and valid configs keep working.
- **B. Match sites exactly.** One format everywhere, but it breaks existing code, so
  the house rules want it in its own PR.
- **C. Leave them.** An API user with `dns: false` still couldn't find where to
  point their domain.

**Why:** it closes the gap that stops the feature working for APIs, at no cost to
existing users.

---

## Files

| File | Change |
|---|---|
| `provider/aws/certificate/` | New component. `certificate.go` lists what each file does |
| `provider/internal/cert/` | New: picks the ARN for an account, and checks region, account, status and coverage. Used by every component below. `cert.go` lists what each file does |
| `provider/internal/dnsrecord/` | New: an internal resource that adds a validation record or reuses it, and never changes or deletes it. `dnsrecord.go` lists what each file does |
| `provider/internal/awssite/` | `domain.go` split into one file per job, plus `keep_dns.go` (tells the CLI what to keep). `awssite.go` lists what each file does |
| `provider/aws/sveltekitsite/`, `webfunction/` | `certificateArn` input, `cloudFrontDomain` output |
| `provider/aws/httpapi/`, `cognitoUserPool/` | The small fixes |
| `cmd/anvil/cmd/keep_dns.go` | Keeps DNS records on the deploy that switches a site; lists everything a run leaves behind |

## Permissions

What the deploying pipeline needs for certificates and DNS. The components create
no IAM roles for this.

| Pipeline | Needs | Doesn't need |
|---|---|---|
| App, with `certificateArn` | `acm:DescribeCertificate` on the certificate (optional) | Any `route53:*`, a Cloudflare token, `acm:RequestCertificate` |
| Platform, with `Certificate` | Requesting, reading and tagging certificates; adding the validation record | Changing or deleting records, `acm:DeleteCertificate` |

## Cost

Public ACM certificates for CloudFront, API Gateway and load balancers are free
([source](https://aws.amazon.com/certificate-manager/pricing/)). Nothing here adds
cost.

## Left out

- **Load balancer:** no component yet.
- **Creating certificates that aren't validated by DNS**, private certificates, and
  importing certificate files. An existing one can still be passed by ARN.
- **Finding the ARN automatically** in the account. It's passed explicitly.
- **Deleting old certificates.** Always left to a person.

---

## For the docs: bringing your own certificate

To be copied to the docs site when this ships.

Pass the ARN of a certificate you already have, and Anvil neither issues one nor
touches your DNS. Your pipeline then needs no Route53 or Cloudflare access.

The certificate must be:

- **in us-east-1**, where CloudFront reads certificates from
- **in the same AWS account as the site**, so each account needs its own
- **issued, and covering every address** the stage serves

### One account

```ts
new anvil.aws.SvelteKitSite('web', {
  path: 'web',
  domain: 'app.example.com',
  certificateArn: {
    prod: ['arn:aws:acm:us-east-1:111111111111:certificate/aaa'],
    nonprod: ['arn:aws:acm:us-east-1:111111111111:certificate/bbb'],
  },
});
```

### An account per stage

List each account's certificate. The order doesn't matter.

```ts
certificateArn: {
  prod: ['arn:aws:acm:us-east-1:333333333333:certificate/ccc'],
  nonprod: [
    'arn:aws:acm:us-east-1:111111111111:certificate/aaa', // dev
    'arn:aws:acm:us-east-1:222222222222:certificate/bbb', // staging
  ],
},
```

### How Anvil picks the certificate

For `anvil deploy --stage staging` into account 222222222222:

1. `staging` is a nonprod stage in `anvil.yaml`, so Anvil reads `nonprod`. A stage
   that was never bootstrapped is nonprod.
2. It finds the ARN with 222222222222 in it.
3. It checks the region, that the certificate is issued, and that it covers
   `app.staging.example.com`.
4. It attaches the certificate to CloudFront.

### Which addresses to cover

| `domain` | Prod | Stage `dev` |
|---|---|---|
| `app.example.com` | `app.example.com` | `app.dev.example.com` |
| `example.com` | `example.com` and `www.example.com` | `dev.example.com` |
| `www.example.com` | `www.example.com` and `example.com` | `www.dev.example.com` |

A wildcard covers one level: `*.example.com` covers `dev.example.com`, but not
`app.dev.example.com` or `example.com`. With `wwwRedirect: false`, prod only needs
the name in `domain`.

### Point your domain at the site

Create a CNAME (or an alias for an apex domain) from the address to the
`cloudFrontDomain` output. This is needed once per stage. To have Anvil do it, set
a provider in `dns`.

### Pull request stages

`app.pr-12.example.com` can't be on a certificate made ahead of time. Leave
`domain` off for those stages and use the CloudFront address. With
`domain: 'example.com'`, a `*.example.com` certificate covers every nonprod stage.

### Messages

| Message | Fix |
|---|---|
| No certificate for this account | Add the ARN from that account to the field for this environment |
| Two certificates for this account | Keep one; it must cover every stage in the account |
| Certificate isn't in us-east-1 | Request it again in us-east-1; certificates can't be moved |
| Certificate doesn't cover an address | Issue one that includes the address named in the message |
| Certificate isn't issued | Add its validation record and wait for ACM |
| Couldn't check the certificate (warning) | Allow `acm:DescribeCertificate` on its ARN, or ignore it if you know it's right |
| Anvil will issue a certificate (notice) | Set the field for this environment if you didn't expect it |

### Renewal

ACM renews certificates it issued with DNS validation while they're in use and the
validation record is still there. The ARN doesn't change. **Certificates you
import into ACM aren't renewed**: import a new version before the old one expires.

---

## For the docs: limiting DNS access

To be copied to the docs site when this ships.

| Setup | DNS access the pipeline needs |
|---|---|
| `certificateArn`, no DNS provider set | None |
| Route53 with `addOnly` and the policy below | Add the listed names; read the zone |
| Route53 | Add, change and delete; can be limited by name |
| Cloudflare | Edit every record in the zone |

### Route53

Allows adding records for `app.example.com` only. The `_*` name is the
certificate's validation record.

```json
{
  "Version": "2012-10-17",
  "Statement": [
    {
      "Effect": "Allow",
      "Action": "route53:ChangeResourceRecordSets",
      "Resource": "arn:aws:route53:::hostedzone/Z123",
      "Condition": {
        "ForAllValues:StringEquals": {
          "route53:ChangeResourceRecordSetsActions": ["CREATE"],
          "route53:ChangeResourceRecordSetsRecordTypes": ["A", "AAAA", "CNAME"]
        },
        "ForAllValues:StringLike": {
          "route53:ChangeResourceRecordSetsNormalizedRecordNames": [
            "app.example.com",
            "_*.app.example.com"
          ]
        }
      }
    }
  ]
}
```

- The role also needs the read actions listed in
  [Site domains and DNS](../site-domains/design.md). Confirm the exact list in
  testing.
- For a stage called `dev`, allow `*.dev.example.com`.
- For an apex or `www` domain on prod, list both names and both `_*` names, or
  set `wwwRedirect: false`.
- Names are lowercase with no trailing dot
  ([source](https://docs.aws.amazon.com/Route53/latest/DeveloperGuide/specifying-conditions-route53.html)).

### Cloudflare

A token is limited to a zone, with DNS read or write. No limit by record name,
or to adding only, was found in Cloudflare's docs
([permissions](https://developers.cloudflare.com/fundamentals/api/reference/permissions/)).
To reduce the risk:

1. **Bring a certificate** and set no DNS provider. The pipeline has no token.
2. **Limit the token** to the one zone, with an expiry and the pipeline's IP
   addresses if they're fixed
   ([source](https://developers.cloudflare.com/fundamentals/api/how-to/restrict-tokens/)).
3. **Delegate a subdomain to Route53**, such as `apps.example.com`, then use the
   Route53 policy above with `dns.zone: 'apps.example.com'`. Works on every
   Cloudflare plan, but its CDN and security don't apply to those names
   ([source](https://developers.cloudflare.com/dns/manage-dns-records/how-to/subdomains-outside-cloudflare/)).

---

## Testing

Results go in `testing.md` next to this file. Renewal and certificate issuance are
AWS's behaviour, so they aren't tested. 🔒 marks a security case.

**Needs:** a test account, a Route53 domain, a Cloudflare zone, and a second AWS
account for the cases marked (2 accounts).

### Phase 0: prove the risky parts before writing the feature

| Case | Expected | If it isn't so |
|---|---|---|
| Make Pulumi forget a Route53 and a Cloudflare record, then deploy without them | Both still exist, and no DNS call is made | The live-site switch needs another design |
| Request two certificates for one name in one account | Same validation record; the second is issued without a new one | The record reuse decision changes |
| Create an identical Route53 record with a `CREATE`-only role | Refused as already existing, so Anvil has to check first | Reuse gets simpler |
| Change a certificate's names | Needs a new certificate | Automatic replacement isn't needed |
| Attach a certificate from another account to CloudFront (2 accounts) | Refused | The account match becomes a choice, not a rule |

### Phase 1: baseline

| Case | Expected |
|---|---|
| `Certificate` with one name on Route53 | Issued in us-east-1; the ARN is an output |
| `Certificate` with several names, one a wildcard | One certificate covering them all |
| `Certificate` with `region` set | Issued in that region |
| `Certificate` on Cloudflare, and with `manual` | Record added; or listed for adding by hand |
| `SvelteKitSite` with `certificateArn` | The certificate is on CloudFront; no certificate or DNS record created; `cloudFrontDomain` is right |
| `WebFunction` with `certificateArn` | Same |
| Add the CNAME by hand | The site answers over HTTPS on its own domain |
| Redeploy with no changes | No diff |
| A site without `certificateArn` | Works exactly as before this change |

### Phase 2: pipelines with little access

| Case | Expected |
|---|---|
| 🔒 Deploy, update and destroy a site with a role denied all `route53:*` and `acm:RequestCertificate` | Works; CloudTrail shows no Route53 calls |
| 🔒 Same, with no `CLOUDFLARE_API_TOKEN` | Works |
| 🔒 Role without `acm:DescribeCertificate` | Warns, naming what wasn't checked and the permission; deploys |
| 🔒 Site with `addOnly` and the documented policy | Deploys; the role is denied changing or deleting a record, and adding `login.<domain>` |
| 🔒 `Certificate` with the add-only policy | Deploys |
| `addOnly` role without the setting, when a record changes or on destroy | The error suggests `addOnly: true` |
| Destroy with `addOnly` | Succeeds; records remain and are listed |
| Certificate and a DNS provider together | Only the site's records are added |
| `Certificate` with `roleArn` for DNS in another account (2 accounts) | Certificate in the deploy account, record in the DNS account |

### Phase 3: picking and refusing certificates (preview)

| Case | Expected |
|---|---|
| Prod and nonprod stages | Each uses its own field |
| Two accounts in `nonprod` (2 accounts) | Each stage uses the ARN for its account, in any order |
| 🔒 No ARN for this account, or an empty list | Fails, naming the account; no certificate is issued |
| Two ARNs for this account | Fails, asking for one |
| Field not set for this environment | Notice, then Anvil issues one |
| Certificate outside us-east-1 | Fails |
| Not issued yet | Fails |
| Covers the domain but not the stage's address | Fails, naming the address |
| Apex domain on prod without `www` | Fails, naming `www`; passes with `wwwRedirect: false` |
| Imported certificate | Warns that ACM won't renew it |
| ARN passed as an output not known at preview | Checked during the deploy, before CloudFront changes |

### Phase 4: changes on a live site

Poll the site's URL throughout. Any failed request fails the case.

| Case | Expected |
|---|---|
| Anvil certificate to `certificateArn`, on Route53 | Site stays up; records kept and listed; old certificate deleted |
| 🔒 The same switch with a role denied Route53 | Works |
| The same switch on Cloudflare, without a token | Works |
| Old validation record after the switch | Still there |
| Switch back to an Anvil certificate | Fails on the kept record, with the fix; works once it's deleted |
| Change `domains` on a certificate in use | New ARN; old one kept and still serving; warning names both |
| Swap the ARN on the site | New certificate served; site stays up |

### Phase 5: `HttpApi` and `CognitoUserPool`

| Case | Expected |
|---|---|
| `HttpApi` with its own certificate and `dns: false` | `apiGatewayDomainTarget` is set; the API answers once DNS points at it |
| `HttpApi` certificate from another region | Fails at preview |
| `CognitoUserPool` certificate outside us-east-1 | Fails at preview |
| Existing valid configs for both | No diff |

### Phase 6: destroy

| Case | Expected |
|---|---|
| Destroy a site using `certificateArn` | Site gone; certificate untouched |
| Destroy a `Certificate` a site still uses | Succeeds; certificate and record kept and listed; site stays up |
| Clean up by hand | No certificates, records or distributions left |

### Unit tests

ARN matching, wildcard coverage (one level, never the apex), hostnames per stage,
each preview error and warning, `addOnly` on every record, and that a
`certificateArn` site creates no ACM or DNS resources.

## Open questions

- Does CloudFront refuse a certificate from another account? No AWS page found that
  says so directly. Phase 0 answers it.
- `HttpApi` looks up the Route53 zone by the full domain, so automatic DNS looks
  broken without `zoneId`. A separate bug from this feature; not fixed here unless
  the maintainer wants it in the same PR.
