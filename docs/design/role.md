# IAM role — `anvil:aws:Role`

**Status:** Implemented (`provider/aws/role`). Trust policy building, wildcard
checks and managed policy validation are unit-tested; **not yet deployed to AWS**.

## What it is

A standalone, least-privilege IAM role for anything that needs AWS access
but isn't an Anvil compute resource: CI, another account, a service outside
AWS. It is a grant target, so every existing resource grant attaches to it
the same way it attaches to a Lambda:

```ts
const deploy = new anvil.aws.Role('deploy', {
  trust: {
    federated: {
      providerArn: 'arn:aws:iam::123456789012:oidc-provider/token.actions.githubusercontent.com',
      conditions: [
        { test: 'StringEquals', variable: 'token.actions.githubusercontent.com:aud', values: ['sts.amazonaws.com'] },
        { test: 'StringLike', variable: 'token.actions.githubusercontent.com:sub', values: ['repo:acme/app:ref:refs/heads/main'] },
      ],
    },
  },
});

const uploads = new anvil.aws.Bucket('uploads');
uploads.grantWrite(deploy);
```

## Decisions

| Decision | Choice | Why |
|---|---|---|
| Trust | **Required**: `services`, `principals` (+ `externalId`), `federated` | A role nobody can assume is a mistake; who may assume it should be written down, not defaulted |
| `"*"` principals | **Always rejected**, no opt-out | A role anybody can assume is never what you want |
| Federated trust | **At least one condition required** | Without a `sub` (or similar) condition, every identity the provider issues tokens for (every GitHub repository) could assume the role |
| Inline statements | **Allow only**, wildcards rejected unless the statement has a `justification` | The same idea as a grant's `justification`: a wildcard is fine when someone wrote down why. Logged at preview and kept as the statement's `Sid` |
| Managed policies | **Each needs a `justification`** | Anvil can't see inside a managed policy, so it can't apply the wildcard rule. The justification is logged and names the attachment, so reordering the list doesn't recreate attachments |
| Max session | **1 hour** (the AWS minimum) | Short-lived credentials by default; raise with `maxSessionDuration` up to 12 hours |
| Grant target | **Yes**, without a security group | A role has no network interfaces, so grants through a VPC endpoint are rejected for it |

## Inputs

| Input | Default | Notes |
|---|---|---|
| `trust.services` | — | Service principals, e.g. `lambda.amazonaws.com` |
| `trust.principals` | — | Account IDs or role/user ARNs |
| `trust.externalId` | — | Adds `sts:ExternalId` to the principals statement |
| `trust.federated` | — | `{ providerArn, conditions: [{ test, variable, values }] }` → `sts:AssumeRoleWithWebIdentity` |
| `statements` | — | `{ actions, resources, justification? }[]`, all in one inline policy |
| `managedPolicies` | — | `{ arn, justification }[]` |
| `permissionsBoundary` | — | Managed policy ARN that caps the role |
| `maxSessionDuration` | `3600` | 3600 to 43200 seconds |
| `description` | — | Shown in the IAM console |
| `hatch.role` | — | Typed overrides on the IAM role |

Outputs: `arn`, `roleName`.

## What counts as a wildcard

- Actions: any `*` (`*`, `s3:*`, `s3:Get*`).
- Resources: `"*"`; an ARN with `*` in the partition, service, region or
  account; or `*` anywhere in the resource name (`table/*`, `table/ord*`,
  `arn:aws:s3:::uploads*`).
- Not wildcards: paths under a named resource (`arn:aws:s3:::uploads/*`,
  `table/orders/index/*`, `function:api:*`).

Resources may be outputs, so they are checked once they resolve: a wildcard
there fails the preview, not the constructor.

## Resources created

| Resource | When |
|---|---|
| `aws:iam/role:Role` | Always |
| `aws:iam/rolePolicy:RolePolicy` (`<name>-policy`) | When `statements` is set |
| `aws:iam/rolePolicyAttachment:RolePolicyAttachment` (`<name>-managed-<hash>`) | One per managed policy |

## Not yet verified on AWS

- Assuming the role from a principal with and without `externalId`, and from
  GitHub Actions with the OIDC trust above.
- A statement whose resources are outputs of other resources.
