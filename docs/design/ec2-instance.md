# EC2 instance — `anvil:aws:Ec2Instance`

**Status:** Implemented (`provider/aws/ec2Instance`), with `grantStartStop`.
Config resolution, secure defaults, instance family detection and grant
scoping are unit-tested; **not yet deployed to AWS**.

## What it is

A single EC2 instance for workloads that don't fit a Lambda: long-running
processes, software that needs a full OS, or anything you want to run on
demand and stop when idle.

```ts
const vpc = new anvil.aws.Vpc('core', {});

const worker = new anvil.aws.Ec2Instance('worker', {
  vpc: { vpcId: vpc.vpcId, privateSubnetIds: vpc.privateSubnetIds, hasNat: true },
  instanceType: 't4g.small',
  ssm: true,
  userData: '#!/bin/bash\ndnf install -y docker\n',
});

const uploads = new anvil.aws.Bucket('uploads', {});
uploads.grantRead(worker);
```

## Decisions

| Decision | Choice | Why |
|---|---|---|
| Placement | **`vpc: { vpcId, privateSubnetIds \| subnetId }`** | Same shape as Lambda's `vpc`, so one object serves both. `privateSubnetIds` uses the first subnet only (an instance lives in one subnet); `subnetId` picks a specific one, e.g. a public subnet |
| Network | **Own security group, no inbound rules, ever** | Same blank-slate model as Lambda. Outbound is only what `hasNat`, `publicIp`, `cidrs`, `allowAllOutbound` and VPC endpoint grants open |
| Access | **SSM Session Manager (`ssm: true`), no key pairs** | No inbound port and no long-lived key. A key pair can still be set with `hatch.ec2Instance.keyName`, but Anvil never opens port 22 |
| Role | **Created per instance, no permissions** | The role only gets what grants add, like a Lambda's. `ssm` attaches `AmazonSSMManagedInstanceCore`, which can read every SSM parameter in the account, so it is opt-in |
| Default AMI | **Latest Amazon Linux 2023 for the instance type's architecture**, read at creation | AL2023 ships the SSM agent. Graviton types (`t4g`, `m7g`, `c7gn`, `a1`, ...) get arm64, everything else x86_64, so the AMI always matches the type with no extra input. The parameter moves every few weeks, so `ami` is in `ignoreChanges`: a new release never replaces an instance. Set `ami` to pin or move |
| Termination protection | **Off by default**, `terminationProtection` opt-in | The component is already `protect: true`, so `pulumi destroy` can't remove it by accident. Termination protection on top would block every Pulumi replacement (e.g. a new `ami` or `userData`) until it is turned off |
| SSM without egress | **Warn at preview** | The agent needs outbound 443 to the `ssm`, `ssmmessages` and `ec2messages` endpoints; with no egress at all the instance can never connect |

## Defaults (`new Ec2Instance('x', { vpc })`)

| Setting | Default | Why |
|---|---|---|
| Instance metadata | IMDSv2 only, hop limit 1, tags off | Blocks SSRF credential theft (IMDSv1) and access from containers on a bridge network. Raise the hop limit with `hatch.ec2Instance.metadataOptions` if containers need the instance role |
| Root volume | Encrypted gp3, AMI's size, deleted with the instance | Encryption at rest with the AWS-managed EBS key, at no cost. gp3 is cheaper than gp2 |
| Public IP | None | `publicIp: true` opts in; AWS charges for public IPv4 addresses while the instance runs |
| Instance type | `t4g.nano` | Cheapest Graviton type; set `instanceType` for real workloads |
| CPU credits | `standard` on burstable types (t2, t3, t3a, t4g) | AWS launches t3/t4g as `unlimited`, which bills for sustained CPU above baseline. Override with `hatch.ec2Instance.creditSpecification` |
| Detailed monitoring | Off | `detailedMonitoring: true` costs about $2.10 per instance per month |
| Termination protection | Off | See above |
| Stop protection | Off | Stopping is how an idle instance stops costing compute |

## Connecting with SSM

`ssm: true` attaches the policy; the agent also needs a route to SSM:

- `publicIp: true` in a public subnet, or `vpc.hasNat: true` in a private one
  (both open outbound 443 to `0.0.0.0/0`), or
- VPC interface endpoints for `ssm`, `ssmmessages` and `ec2messages`, opened
  to the instance with `grantEndpointAccess`.

## Grants

| Grant | Scoped actions (on the instance ARN) | Unscoped (`"*"`) |
|---|---|---|
| `instance.grantStartStop(target)` | `ec2:StartInstances`, `ec2:StopInstances` | `ec2:DescribeInstances` |

`grantStartStop` is for whatever starts and stops the instance on a schedule
or on demand, e.g. a scheduled Lambda that stops dev or standby instances
outside working hours. `ec2:DescribeInstances` has no resource-level
permissions, so it goes in a separate `-unscoped` policy; it is read-only.

`Ec2Instance` is also a grant target, like `Lambda`: any resource grant
(`bucket.grantRead(worker)`, `queue.grantSendMessage(worker)`) attaches to the
instance role, and it can take grants through a VPC endpoint (it has a
security group). In Go, wrap it with `anvil.Ec2InstanceTarget(name, inst)`.

## Tooling changes

- `generate_schemas.go` drops `oneOf` variants that reference an upstream
  resource rather than a type (`iamInstanceProfile` accepts a string or an
  `InstanceProfile` resource); the SDK generator can't resolve those.
- `"x-hatch-exclude"` in a component's `schema.json` lists sidecar hatch keys
  not to publish. `aws:ec2/instance:Instance` has a deprecated
  `networkInterfaces` property whose replacement is a separate resource the
  component never creates, so `hatch.networkInterfaces` would do nothing.
- `defaults.vpc.allowAllOutbound` applies to `Ec2Instance` in all three SDKs.

## Resources created

IAM role, instance profile, security group, egress rules (as configured),
SSM policy attachment (`ssm`), EC2 instance.

## Not yet verified on AWS

- The AL2023 parameter lookup per architecture, and `ignoreChanges` on `ami`
  across a parameter update.
- `creditSpecification` and `disableApiTermination` on update.
- An SSM session through a NAT and through VPC endpoints.
- `grantStartStop` from a scheduled Lambda.
