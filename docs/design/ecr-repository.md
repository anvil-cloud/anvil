# ECR repository — `anvil:aws:EcrRepository`

**Status:** Implemented (`provider/aws/ecrRepository`), with `grantPull` and
`grantPush`. Config resolution, secure defaults, the lifecycle policy and
grant scoping are unit-tested; **not yet deployed to AWS**.

## What it is

A private container image repository with researched defaults, for any
compute that runs images (Lambda container images, ECS, EC2):

```ts
const images = new anvil.aws.EcrRepository('images', {});

const fn = new anvil.aws.Lambda('processor', {
  runtime: 'nodejs24.x',
  handler: 'src/index.handler',
});
images.grantPull(fn);
```

## Decisions

| Decision | Choice | Why |
|---|---|---|
| Tags | **Immutable** | A deployed tag always means the same image; a push can't silently change what runs |
| Scanning | **Basic scan on push** | No charge, and findings are there when you look |
| Encryption | **AES256**, `kmsKeyArn` opt-in | Encrypted at rest at no cost; a customer managed key adds KMS key and request cost |
| Lifecycle | **Untagged images expire after 14 days**; tagged images only with `keepImages` | Count-based expiry of tagged images can delete an image that is still deployed. Untagged images can't be deployed by tag, so they are safe to expire |
| Destroy | **`forceDelete` off** | A destroy fails while images remain, instead of deleting them |
| `GetAuthorizationToken` | **Separate `-unscoped` policy** | The action has no resource type, so AWS only accepts `"*"`. Keeping it apart leaves every other action scoped to the repository ARN |
| VPC endpoints | **Grants don't take `endpoint`** | Pulling through endpoints needs `ecr.api`, `ecr.dkr` and the S3 gateway endpoint, which one option can't express. Use `grantEndpointAccess` for the network side |

## Inputs

| Input | Default | Notes |
|---|---|---|
| `mutableTags` | `false` | `true` lets a tag be pushed again |
| `scanOnPush` | `true` | Basic scanning |
| `kmsKeyArn` | — | Customer managed key. Changing it replaces the repository |
| `keepImages` | — | Expire tagged images beyond the most recent N |
| `forceDelete` | `false` | Delete on destroy even with images |
| `hatch.ecrRepository` | — | Typed overrides on the repository |

Outputs: `arn`, `repositoryName`, `repositoryUrl`, `registryId`.

## Grants

| Grant | Scoped to the repository ARN | Unscoped (`"*"`) |
|---|---|---|
| `grantPull(target)` | `ecr:BatchCheckLayerAvailability`, `ecr:BatchGetImage`, `ecr:GetDownloadUrlForLayer` | `ecr:GetAuthorizationToken` |
| `grantPush(target)` | `ecr:BatchCheckLayerAvailability`, `ecr:BatchGetImage`, `ecr:InitiateLayerUpload`, `ecr:UploadLayerPart`, `ecr:CompleteLayerUpload`, `ecr:PutImage` | `ecr:GetAuthorizationToken` |

`BatchGetImage` is in `grantPush` because docker and buildx read the manifest
back during a push.

### Grant generator change

Two small additions to `scripts/grants`, usable by any resource:

- `unscopedActions` + `unscopedReason` on a grant: the actions go in a second
  policy named `<grant>-unscoped` on `"*"`, with the reason emitted as a
  comment in the TS and Python SDKs. The generator fails the build if the
  reason is missing or the grant also uses paths, indexes or full access.
- `baseArnOnly` on a resource: scope to the ARN without `<arn>/*`, for
  resources with no IAM sub-resources.
- `endpointService` is now optional; grants without one reject `endpoint`.

## Resources created

| Resource | When |
|---|---|
| `aws:ecr/repository:Repository` | Always |
| `aws:ecr/lifecyclePolicy:LifecyclePolicy` | Always |

## Not yet verified on AWS

- A pull with only `grantPull` and a push with only `grantPush`.
- Lifecycle expiry of untagged images, and of tagged images with `keepImages`.
- A KMS-encrypted repository.
