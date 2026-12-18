# anvil-cloud

**Cloud infrastructure that's secure by default — not by accident.**

Anvil wraps raw cloud resources into opinionated, production-ready components. No boilerplate. No copy-pasting security configs. Just declare what you need.

Built on [Pulumi](https://www.pulumi.com/).

## Install

```bash
pip install anvil-cloud
```

## Secure by default

Every Anvil component ships with defaults aligned to production from day one — public access blocked, encryption enforced, cost tags applied. The goal isn't to make compliance automatic, but to make it a platform you can actually build on.

## The App class

Every Anvil program starts with `anvil.App()`. The `run` callback receives a `Context` with:

- `ctx.stage` — current deployment stage (defaults to your OS username for dev isolation)
- `ctx.project` — project name from `anvil.yaml`
- `ctx.export(name, value)` — export stack outputs
- `ctx.providers` — named cloud providers for multi-region / multi-account
- `ctx.ref(id)` — reference a resource declared elsewhere (see below)

## Forward references (`ctx.ref`)

Normally you reference a resource through the variable it's assigned to, which
means it must be declared first. `ctx.ref("id")` lets you reference a resource by
its **logical name** — even one declared **later** in the program:

```python
def infra(ctx: anvil.Context):
    fn = anvil.aws.Lambda("processor",
        runtime=LambdaRuntime.NODEJS20_X,
        handler="src/index.handler",
        environment={
            # forward reference — `db` is declared below
            "DSQL_ENDPOINT": ctx.ref("db").endpoint,
        },
    )

    db = anvil.aws.DSQL("db", schemas=[...])
```

`ctx.ref("db").endpoint` resolves to the *same* output as `db.endpoint` — they're
interchangeable.

This is an **escape hatch** for cases where declaration order is awkward; most
code references resources directly. Two things to know:

- **Keep references flowing one direction.** Because you can point either way, you
  can accidentally create a cycle (A references B's output *and* B references A's).
  That deadlocks the deploy rather than erroring cleanly — so don't do it.
- A typo or never-declared id fails with a clear error before anything deploys.

> Running locally: `anvil deploy` uses whatever `python3` is on your `PATH`, so
> **activate your project venv first** (`source .venv/bin/activate`) or the program
> can't import `pulumi`.

## Grants

Grants are how Anvil wires permissions between resources. Instead of writing IAM policies by hand, you call a grant method on the resource being accessed, and Anvil creates a least-privilege IAM policy on the target's role.

A Lambda reading from a Bucket:

```python
import anvil_cloud as anvil

def infra(ctx: anvil.Context):
    bucket = anvil.aws.Bucket("uploads")

    fn = anvil.aws.Lambda("processor",
        runtime="nodejs24.x",
        handler="src/index.handler",
        environment={"BUCKET_NAME": bucket.bucket_name},
    )

    # s3:GetObject + s3:ListBucket on the bucket, scoped to user/*
    bucket.grant_read(fn, paths=["user/*"])

anvil.App(run=infra)
```

What Anvil does under the hood:

- Creates an IAM `RolePolicy` on the target's role, scoped to the exact actions and resources
- No manual ARN wiring, no hand-written policy JSON

### Through a VPC endpoint

When a Lambda runs in a VPC and reaches an AWS service through an Anvil `VpcEndpoint`, pass the endpoint on the grant:

```python
vpc = anvil.aws.Vpc("core")
net = {"vpc_id": vpc.vpc_id, "private_subnet_ids": vpc.private_subnet_ids}

sqs_endpoint = anvil.aws.VpcEndpoint("sqs", service="sqs", **net)
queue = anvil.aws.Queue("orders")
fn = anvil.aws.Lambda("processor",
    runtime="nodejs24.x",
    handler="src/index.handler",
    vpc=net,
)

queue.grant_send_message(fn, endpoint=sqs_endpoint)
```

The grant then also:

- adds ingress 443 on the endpoint's security group from the Lambda's own security group, and egress 443 on the Lambda's security group to the endpoint (once per Lambda and endpoint, however many grants share them);
- limits the IAM statement to that endpoint with `aws:SourceVpce`, so the permission doesn't work if the credentials are used from anywhere else.

The Lambda only ever carries its own security group, so compute sharing an endpoint can't reach each other. The endpoint's `service` must match the grant (`sqs` for a queue, `s3` for a bucket, and so on), or the grant fails at preview. With private DNS, every call to that service from inside the VPC resolves to the endpoint, so grant every Lambda that uses the service through it, even if the VPC also has NAT.

`dsql.grant_connect(fn, ...)` does the same on port 5432 when the cluster was created with `vpc` and without `has_nat`.

### Services without an Anvil component

For services like Secrets Manager, KMS, SSM, STS, ECR or CloudWatch Logs, use `grant_endpoint_access`:

```python
secrets_endpoint = anvil.aws.VpcEndpoint("secrets", service="secretsmanager", **net)

anvil.grant_endpoint_access(fn, secrets_endpoint,
    actions=["secretsmanager:GetSecretValue"],
    resources=[db_secret_arn],
)
```

It opens the same security group rules as a resource grant. With `actions` and `resources`, it also adds an IAM statement limited to the endpoint with `aws:SourceVpce`. Every action must belong to the endpoint's service. Leave both out to open the network only, when the IAM permissions come from elsewhere.

### Container images

`EcrRepository` is a private image repository with immutable tags, scan on push and expiry of untagged images after 14 days:

```python
images = anvil.aws.EcrRepository("images")
images.grant_pull(fn)
```

`grant_pull` and `grant_push` scope every action to the repository, except `ecr:GetAuthorizationToken`, which AWS only accepts on `"*"`; it goes in a separate `-unscoped` policy.

### EC2 instances

`Ec2Instance` runs in your VPC with IMDSv2 only, an encrypted root volume, no public IP and a security group with no inbound rules. Connect with SSM Session Manager instead of SSH:

```python
worker = anvil.aws.Ec2Instance("worker",
    vpc={"vpc_id": vpc.vpc_id, "private_subnet_ids": vpc.private_subnet_ids, "has_nat": True},
    ssm=True,
)
uploads.grant_read(worker)
worker.grant_start_stop(scheduler)
```

It is a grant target like a Lambda. `grant_start_stop` lets another resource start and stop it, e.g. a scheduled function that stops dev instances overnight.

### Allowing all outbound (opt-in)

Every security group Anvil creates (Lambda, VPC endpoint, DSQL endpoint) starts with no outbound rules: outbound is only what grants, `cidrs` and `hasNat` open. To put back AWS's default rule (all traffic to 0.0.0.0/0), opt in for the whole app or per resource. A resource's own setting wins, and `anvil preview` warns for every group it applies to. The VPC's default security group always stays locked.

```python
anvil.App(
    run=infra,
    defaults=anvil.DefaultsConfig(
        vpc=anvil.VpcDefaultsConfig(allow_all_outbound=True),   # every Anvil security group
    ),
)

# inside infra: this one stays locked
anvil.aws.Lambda("payments",
    runtime="nodejs24.x",
    handler="backend/payments.handler",
    vpc={**net, "allow_all_outbound": False},
)
```

`VpcEndpoint` takes `allow_all_outbound` directly, and `DSQL` takes it in `vpc`.

## SvelteKit deployment

Deploy a SvelteKit app to AWS with a single component. Anvil provisions S3, CloudFront, ACM, Lambda (via Lambda Web Adapter), and the DNS records in Route53 or Cloudflare — with HTTPS and a custom domain out of the box:

```python
import anvil_cloud as anvil

def infra(ctx: anvil.Context):
    site = anvil.aws.SvelteKitSite("web",
        path="web",  # the SvelteKit project folder — Anvil runs the build
        domain="myapp.com",  # prod; other stages get <stage>.myapp.com
        dns={"cloudflare": {}},  # optional: route53 (auto-detected) | cloudflare | manual
    )
    ctx.export("url", site.url)

anvil.App(run=infra)
```

Prod stages serve `domain` as written. Every other stage inserts its stage name above the zone: stage `damien` serves `damien.myapp.com` for `domain: 'myapp.com'`, and `www.damien.myapp.com` for `www.myapp.com`. On prod, an apex or `www` domain also answers on the other name, which redirects to it (`wwwRedirect: false` turns this off).

Anvil creates the certificate validation and site records itself, and never overwrites a record it didn't create:

| `dns` | What Anvil does |
| --- | --- |
| `route53: {}` | Creates the records in the public hosted zone for the domain, in this account or the account of `route53.roleArn`. Used automatically when such a zone is found. |
| `cloudflare: {}` | Creates the records in the Cloudflare zone, proxied by default (`cloudflare.proxied`). Reads `CLOUDFLARE_API_TOKEN` from the shell (on destroy too); the token needs Zone > Zone > Read and Zone > DNS > Edit on that zone, plus Zone > Transform Rules > Edit with `originProtection`. |
| `manual: true` | Creates nothing. The `dnsRecords` output lists the records to add. Used automatically when no Route53 zone is found. |

With Cloudflare, set the zone's SSL/TLS mode to "Full (strict)". Proxied names two levels deep (`www.damien.myapp.com`) need Cloudflare's Advanced Certificate Manager, or `cloudflare: { proxied: false }`. Proxied sites can still be reached at their CloudFront URL unless `originProtection` is on; with it, Anvil adds one Cloudflare Transform Rule per site (Free plans allow 10 per zone). The deploy warns about each of these. See [docs/design/site-domains.md](https://github.com/anvil-cloud/anvil/blob/master/docs/design/site-domains.md) for the details.

## Escape hatch

Every component accepts a `hatch` argument — an escape hatch to override the underlying resource config when you need to break from the defaults:

```python
bucket = anvil.aws.Bucket("custom",
    data_classification="non-sensitive",
    hatch=anvil.aws.BucketHatchArgsArgs(
        overrides=anvil.aws.BucketOverridesArgs(
            force_destroy=True,
            tags={"env": "dev"},
        ),
    ),
)
```

## Requirements

- Python >= 3.8
- Pulumi >= 3.0.0
- Anvil CLI: `curl -fsSL https://raw.githubusercontent.com/anvil-cloud/anvil/master/install.sh | sh`

## Links

- [Docs](https://anvilcloud.dev)
- [GitHub](https://github.com/anvil-cloud/anvil)
- [npm SDK](https://www.npmjs.com/package/@anvil-cloud/sdk)
- [Go SDK](https://pkg.go.dev/github.com/anvil-cloud/anvil/sdk/go/anvil)

## License

Apache-2.0
