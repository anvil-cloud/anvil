# Ec2Instance and AutoScalingGroup — `anvil:aws:Ec2Instance`, `anvil:aws:AutoScalingGroup`

**Status:** In review (PR #172). Decisions are recorded here as they are made,
with the reasoning, so the implementation and the user docs can quote it.
**Author:** Zebebles (component, PR #172) · review decisions with the maintainer · **PR:** #172
**Component folders:** `provider/aws/ec2Instance/`, `provider/aws/autoScalingGroup/`

This file merges the contributor's original design (PR #172) with the
maintainer review that followed. Where they disagreed, the review's decision
is what's recorded.

Anvil's pillars, in the order the review went through them: security and
least privilege, then dev experience, then cost.

---

## Proposal

**What it is:** a single EC2 instance for workloads that don't fit a Lambda:
long-running processes, software that needs a full OS, or anything you want to
run on demand and stop when idle. With `scaling`, or as an `AutoScalingGroup`,
the same machine runs as a group of identical, replaceable boxes.

**Minimal example**

```ts
const vpc = new anvil.aws.Vpc('core', { nat: { natType: 'gateway' } });

const worker = new anvil.aws.Ec2Instance('worker', {
  vpc: { ...vpc.network, nat: { enabled: true } },
  instanceType: 't4g.small',
  ssm: { enabled: true },
});
```

**Defaults that still hold from PR #172**

| Setting | Default | Why |
|---|---|---|
| Network | Own security group, no inbound rules until `grantNetworkAccess` | Same blank-slate model as Lambda |
| Access | SSM Session Manager, no key pairs | No inbound port and no long-lived key. A key pair can still be set with `hatch.ec2Instance.keyName`, but Anvil never opens port 22 |
| Role | Created per instance, no permissions | The role only gets what grants and `permissions` add, like a Lambda's |
| Default AMI | Latest Amazon Linux 2023 for the instance type's architecture, read at creation | AL2023 ships the SSM agent. Graviton types (`t4g`, `m7g`, `c7gn`, `a1`, ...) get arm64, everything else x86_64. The parameter moves every few weeks, so `ami` is in `ignoreChanges`: a new release never replaces an instance. Set `ami` to pin or move |
| Instance metadata | IMDSv2 only, hop limit 1, tags off | Blocks SSRF credential theft (IMDSv1) and access from containers on a bridge network |
| Root volume | Encrypted gp3, the image's size | Encryption at rest with the AWS-managed EBS key, at no cost. gp3 is cheaper than gp2 |
| CPU credits | `standard` on burstable types (t2, t3, t3a, t4g) | See Cost 2 |
| Detailed monitoring | Off | See Cost 4 |
| Termination protection | Off, `terminationProtection` opt-in | The component is already `protect: true`. Termination protection on top would block every Pulumi replacement until it is turned off (G5) |
| Stop protection | Off | Stopping is how an idle instance stops costing compute |
| SSM without egress | Warn at preview | The agent can never connect without a path to SSM (3, DX 5) |

**What Anvil creates**

IAM role, instance profile, security group, egress rules (as configured) and
the EC2 instance. As configured: a minimal SSM policy (3), the
credential-pinning Deny (1), an inline `permissions` policy (4), an optional
data volume and attachment (9 + 10), a KMS key with `createKey` (6), an AWS
Backup vault, plan, selection and service role with `storage.backup` (G6), SSM
associations for `patching` (2, 2a), and with `scaling` or an
`AutoScalingGroup`, a launch template and an Auto Scaling group instead of the
instance (Cost 5 / Scaling).

**Files**

| File                                      | Feature                                                           |
| ----------------------------------------- | ----------------------------------------------------------------- |
| `ec2Instance.go`                          | Main file: args, outputs, wiring, validation                      |
| `network.go`                              | `vpc`, `nat`, `cidrs`, subnet choice (0, DX 3)                    |
| `role.go`                                 | Instance role and credential pinning (1)                          |
| `permissions.go`                          | `permissions` inline statements (4)                               |
| `ssm.go`                                  | `ssm`, session logging (3, G4)                                    |
| `patching.go`, `schedule.go`              | `patching` and the standard `{ cron, timezone }` schedule (2, 2a) |
| `image.go`                                | Default AL2023 image per architecture (DX 1)                      |
| `metadata.go`                             | IMDS defaults and `imdsV1.justification`                          |
| `encryption.go`                           | `encryption` (6, G1)                                              |
| `storage.go`, `backup.go`                 | `storage` root, data and backup (9 + 10, G6)                      |
| `spot.go`                                 | `spot` (Cost 3)                                                   |
| `scaling.go`, `deployment.go`             | `scaling` and `deployment` (Cost 5 / Scaling, G3, G7, G8)         |
| `checks.go`                               | Read-only preview checks of account settings (8)                  |
| `grants.go`                               | `grantStartStop`, `grantNetworkAccess` (4, 11)                    |
| `*_test.go`                               | One test file per feature                                         |
| `../autoScalingGroup/autoScalingGroup.go` | `AutoScalingGroup`: the same build with top-level size settings   |

**Tooling changes (PR #172)**

- `generate_schemas.go` drops `oneOf` variants that reference an upstream
  resource rather than a type (`iamInstanceProfile` accepts a string or an
  `InstanceProfile` resource); the SDK generator can't resolve those.
- `"x-hatch-exclude"` in a component's `schema.json` lists sidecar hatch keys
  not to publish. `aws:ec2/instance:Instance` has a deprecated
  `networkInterfaces` property whose replacement is a separate resource the
  component never creates, so `hatch.networkInterfaces` would do nothing.
- `defaults.vpc.allowAllOutbound` applies to `Ec2Instance` in all three SDKs.

---

## Research summary

Desk research against AWS docs, done during the review. Sources are linked in
each decision's Why.

### Verification research (2026-12-18)

Desk research against AWS docs; everything marked **test** still needs a real
deployment.

#### Credential pinning (item 1)

- AWS's own pattern (Security Blog, Mar 2023) denies when
  `aws:ec2InstanceSourceVPC != ${aws:SourceVpc}`, scoped with
  `Null ec2:SourceInstanceARN = false` and `BoolIfExists aws:ViaAWSService = false`.
  It **assumes VPC endpoints**: through public endpoints `aws:SourceVpc` is
  null, so the plain pattern denies everything that goes through NAT.
- Our design (deny only when the VPC doesn't match **and** `aws:SourceIp` is
  not a NAT public IP, both in one condition block) is the combination AWS
  documents elsewhere for "IPs or VPC endpoints" (Deadline Cloud network
  restriction guide). Negated operators match a missing key, so: endpoint
  traffic passes on the VPC, NAT traffic passes on the IP, off-box use is
  denied. **Test** both paths and an off-box replay.
- AWS adds a second statement pinning `aws:ec2InstanceSourcePrivateIPv4` to
  `${aws:VpcSourceIp}`, which also stops reuse from _another instance in the
  same VPC_. It only works on endpoint traffic (NAT hides the instance IP).
  Candidate addition: add it, scoped to endpoint requests.
- AWS's SCP excludes `arn:aws:iam::*:role/aws:ec2-infrastructure` so EC2 can
  use KMS to mount encrypted volumes. Our deny sits on the instance role, not
  an SCP, so that principal isn't affected; **test** a `createKey` volume
  attach anyway. The Org SCP (`pinInstanceCredentials`) must include it.
- IPv6 isn't covered by the keys; Anvil's Vpc is IPv4-only today.

#### Minimal SSM policy (item 3)

- Confirmed: AWS documents a session-only custom role with exactly
  `ssm:UpdateInstanceInformation` + `ssmmessages:CreateControlChannel/
CreateDataChannel/OpenControlChannel/OpenDataChannel`. Removing
  `OpenControlChannel` breaks the agent.
- `ec2messages` isn't needed: from SSM Agent 3.3.40.0 the agent uses
  `ssmmessages` whenever it's allowed, and Regions launched from 2024 only
  support `ssmmessages`. **DX 5 docs change:** the endpoints for SSM without
  NAT are `ssm` + `ssmmessages` (two, not three); **test** a session with no
  `ec2messages` endpoint.
- **Patching needs more** than the session policy. From
  AmazonSSMManagedInstanceCore (23 actions, all on `*`), patching uses
  `ssm:GetDeployablePatchSnapshotForInstance`, `ssm:PutInventory`,
  `ssm:PutComplianceItems`, `ssm:GetDocument`/`DescribeDocument`, and, if
  scheduled through a State Manager association, `ssm:ListInstanceAssociations`,
  `ssm:DescribeAssociation`, `ssm:UpdateInstanceAssociationStatus`. It also
  reads AWS-owned buckets (`s3:GetObject` on `aws-ssm-<region>/*`,
  `patch-baseline-snapshot-<region>/*`, `aws-patch-manager-<region>-<suffix>/*`),
  which must be explicit in the role when going through an S3 endpoint.
  So `patching` attaches its own policy; still no `ssm:GetParameter*`.
  Exact list to **test**.

#### Data disk at `/dev/sdf` (items 9–10)

- Confirmed: Amazon Linux ships a udev rule (via `ebsnvme-id`) that links the
  block-device-mapping name (e.g. `/dev/sdf`) to the NVMe device. Not stated
  for AL2023 specifically; Fedora has had bugs with partition links.
  **Test** on AL2023.
- New issue: the data volume is attached by a separate attachment _after_
  the instance starts, so first-boot userData can run before `/dev/sdf`
  exists. The docs snippet must wait for the device (or mount via fstab with
  `nofail` plus a systemd wait), not assume it's there.

#### Hibernation (Cost 3)

- t4g, m7g, c7g and most current Graviton and x86 families support it; not
  bare metal; RAM under 150 GiB on Linux.
- AL2023 AMIs from 2023.09.20 (x86) / 2024.07.01 (Arm); the latest
  parameter is fine. The AL2023 _minimal_ AMI needs extra setup.
- Root must be EBS (gp2/gp3/io1/io2), encrypted (always true in Anvil), and
  big enough for RAM plus OS; AWS gives no multiplier, so preview checks
  `root >= RAM + image size`.
- Hibernation is set at launch and can't be enabled on an existing instance,
  so switching `onInterruption` to `hibernate` replaces the box (preview
  shows it). Spot needs a persistent request (we always use one) and no
  launch group. **Test** a Spot hibernate interruption on t4g.

#### Patching vs the AL2023 release lock (item 2)

- AL2023 instances are locked to their release; **new security updates only
  appear in new release versions**, and moving needs
  `dnf upgrade --releasever=latest` (or a new AMI).
- Patch Manager on AL2023 runs the equivalent of
  `dnf upgrade-minimal --security ...` against the configured repos. No AWS
  page says it moves the release. If it doesn't, `scan` would report
  compliant and `inPlace` would install nothing new while the box falls
  behind. **Test first**; the likely fix is for `inPlace` to run
  `dnf upgrade --releasever=latest` (then reboot if the hint file
  `/run/smart-restart/reboot-hint-marker` exists), and for `scan` to also
  check `dnf check-release-update` (fixed for a reporting bug in
  2023.10.20260120).

Decision recorded in decision 2a (`inPlace` and `scan` on AL2023).

#### Rollouts above `max` and the vCPU quota (Scaling 3)

- Confirmed: with max healthy above 100%, an instance refresh can go above
  the group's `max`; AWS says it's then limited only by account quotas.
- New accounts default to **5 vCPUs** for Running On-Demand Standard
  instances (A, C, D, H, I, M, R, T, Z share it, per Region; it grows with
  usage). Stopped instances don't count.
- Example: 2 × `t4g.small` (2 vCPUs each) rolling out at 200% peaks at
  8 vCPUs, over the default; the refresh fails partway and rolls back.
- Preview should read the quota (Service Quotas `L-1216C47A`, read-only) and
  warn when peak vCPUs (`max` × 2 × vCPUs per type, plus other running
  instances) won't fit. Spot has a separate quota.

---

## Decisions

In pillar order. Each decision records what was chosen, the options weighed
where there were several, and why.

### Security and least privilege

#### 0. How compute gets out of the VPC: `nat` and `cidrs`

**Applies to:** Lambda, DSQL, Ec2Instance, Vpc. Its own change, not part of #172.

**Decision**

The Vpc reports **facts**; the compute declares **intent**.

```ts
const vpc = new anvil.aws.Vpc('core', { nat: { natType: 'gateway' } });
// new outputs: vpc.hasNat, vpc.natPublicIps, vpc.network = { vpcId, privateSubnetIds, hasNat }

new anvil.aws.Ec2Instance('worker', {
  vpc: {
    ...vpc.network,
    nat: { enabled: true }, // TCP 443 → 0.0.0.0/0
    cidrs: [
      { range: '3.24.0.0/14', ports: [5432] }, // a vendor's Postgres (public range, goes through NAT)
      { range: '10.1.0.0/16', ports: [5432] }, // a peered VPC (private range)
    ],
  },
});
```

| Input                                       | Creates                                                                                        | Checked at preview                                                            |
| ------------------------------------------- | ---------------------------------------------------------------------------------------------- | ----------------------------------------------------------------------------- |
| `nat: { enabled: true }`                    | TCP egress to `0.0.0.0/0` on 443                                                               | Fails if the network has no NAT (and, for an instance, no public IP)          |
| `nat: { enabled: true, ports: [443, 587] }` | One rule per port to `0.0.0.0/0`. `ports` **replaces** the default, so list 443 if you need it | Preview prints the effective rules, e.g. `587 → 0.0.0.0/0 (443 not included)` |
| `cidrs: [{ range, ports }]`                 | One rule per port to that range                                                                | A public range fails without NAT; a private range never needs NAT             |
| Nothing                                     | No egress at all                                                                               |                                                                               |

`nat.ports` only ever means "to anywhere". A private range under `nat` is
rejected and pointed at `cidrs`. `publicIp` gives an instance an address and
nothing else: it no longer opens egress by itself.

**Why**

- **Detecting NAT is good; acting on it silently is not.** Today `hasNat` is
  both a fact (the subnet routes through NAT) and a permission (open 443 to
  the internet). If Anvil detected NAT and opened egress automatically, every
  Lambda in a VPC that has NAT for _other_ workloads would gain a path to the
  internet nobody asked for: a PII-processing function could then send data
  anywhere. So the fact comes from the Vpc, and the permission stays explicit.
- **A mistake fails at preview, not at runtime.** Asking for `nat` in a VPC
  with no NAT, or removing NAT from a Vpc that compute depends on, is a
  preview error that names the Vpc. Today it is a timeout in production.
- **`cidrs` is top-level because a security group rule doesn't know the
  route.** "TCP 5432 → 3.24.0.0/14" is the same rule whether the packet leaves
  through NAT, peering or a VPN; the subnet's route table decides the path.
  AWS models it the same way: security groups filter by destination and port
  ([SEC05-BP02](https://docs.aws.amazon.com/wellarchitected/latest/framework/sec05-bp02.html)),
  route tables are a separate layer. Nesting `cidrs` under `nat` would split
  destinations across two lists by a property the rule can't enforce.
- **`nat` stays small so review is easy.** "What can reach the whole internet,
  and on which ports?" is answered by reading `nat` on each resource. Anything
  narrower is in `cidrs`.
- **`enabled` is required** so `nat: {}` can't exist, and so a stage can turn
  it off without restructuring config (`nat: { enabled: stage === 'prod' }`).

##### Not done here

- Domain allow-lists (`api.stripe.com`). Security groups can't filter by name.
  AWS's recommended layer is DNS Firewall, which applies per VPC, so it belongs
  on the Vpc component (follow-up: on by default with AWS's managed
  threat-intelligence lists). Per-workload SNI filtering needs Network
  Firewall, roughly $290 a month per AZ, which doesn't fit Anvil's cost stance.
- Managed prefix lists as a `cidrs` destination (follow-up).

---

#### 1. Instance credentials only work from where the instance is

**Applies to:** Ec2Instance (the condition keys exist only for credentials
issued to an EC2 instance; Lambda is unaffected).

**Decision (option D)**

On by default. Anvil adds one Deny statement to the instance role:

> Deny every action made with this instance's credentials, unless the request
> comes from this instance's VPC (through a VPC endpoint) or from one of the
> Vpc's NAT public IPs. Requests AWS services make on the instance's behalf
> are exempt.

```json
{
  "Sid": "AnvilPinInstanceCredentials",
  "Effect": "Deny",
  "Action": "*",
  "Resource": "*",
  "Condition": {
    "StringNotEquals": { "aws:SourceVpc": "${aws:EC2InstanceSourceVPC}" },
    "NotIpAddress": { "aws:SourceIp": ["<vpc.natPublicIps>"] },
    "Null": { "ec2:SourceInstanceARN": "false" },
    "BoolIfExists": { "aws:ViaAWSService": "false" }
  }
}
```

(Shape to be confirmed against the IAM condition key reference and tested on
AWS before release.)

- Opt out with `pinCredentials: false`, which warns at every preview.
- fck-nat gets an Elastic IP, so its public IP is stable (about $3.60 a month,
  the same as any public IPv4 address). NAT gateways already have one.
- An instance with `publicIp` can only be pinned to the endpoint path: its
  public IP changes on stop and start. Preview says so.

**Why**

- **The threat is real and common.** Anything that gets code running on the
  instance (a vulnerable dependency, an exposed admin panel) can read the
  role's credentials from the instance metadata service. IMDSv2 with hop limit
  1 stops most SSRF, but not code execution. Without this statement, the
  attacker copies the credentials and uses them from their own machine, with
  every permission the instance was granted, for as long as they stay valid.
- **With it, stolen credentials are worthless off the box.** Calls from
  anywhere other than the instance's VPC or its NAT are denied. The attacker
  can still act _from_ the instance, which no policy can prevent, but they
  can't take the access with them, and the denied calls plus GuardDuty's
  credential-exfiltration finding make the theft visible.
- **AWS built these keys for exactly this.**
  [`aws:EC2InstanceSourceVPC` and `aws:EC2InstanceSourcePrivateIPv4`](https://aws.amazon.com/blogs/security/how-to-use-policies-to-restrict-where-ec2-instance-credentials-can-be-used-from)
  (March 2023) are unique to each instance's copy of the credentials.
- **One statement on the role, not one per grant.** It covers every grant,
  including ones added later, and nobody has to remember it.
- **It must not break normal use.** Calls through VPC endpoints carry
  `aws:SourceVpc`; calls through NAT come from the NAT's public IP. Both are
  allowed. That is why fck-nat needs an Elastic IP: without one, its IP
  changes when it restarts, and every AWS call from the instance would be
  denied until the next deploy.
- **Default on, because users won't know to ask for it.** It costs nothing
  with NAT gateways and about $3.60 a month with fck-nat. The opt-out exists
  for setups Anvil can't see (e.g. a proxy or a NAT Anvil didn't create) and
  is loud, like `allowAllOutbound`.

##### Options that were considered

| Option                     | What it does                                  | Why not chosen                                                                                                                                                                                                          |
| -------------------------- | --------------------------------------------- | ----------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| A. Nothing                 | Rely on IMDSv2 and GuardDuty                  | Stolen credentials work from anywhere                                                                                                                                                                                   |
| B. Endpoint-only instances | Deny only when the instance has no NAT        | Most instances have NAT, so most stay open                                                                                                                                                                              |
| C. Opt-in                  | Same Deny as D, per instance when asked       | Protection depends on knowing to ask                                                                                                                                                                                    |
| **D. On by default**       | **Chosen**                                    |                                                                                                                                                                                                                         |
| E. Organization-wide SCP   | AWS's data-perimeter SCP across every account | Only for Org users; noted as a later Org guardrail (`pinInstanceCredentials` in `contributing/design/org/06-guardrails.md`). D and E stack: D covers Anvil instances everywhere, E covers instances Anvil didn't create |

---

#### 2. Patching the OS

**Applies to:** Ec2Instance.

**Decision**

Patching is the user's responsibility; Anvil makes the risk visible and offers
an opt-in way to automate it.

- **Default: warn at preview.** When the instance was created from the
  default AL2023 image and newer releases exist, every preview says so, e.g.
  `worker runs AL2023 2026.12.01, 3 releases behind (latest 2027.03.10). See patching.`
  Free, changes nothing.
- **Opt-in: a `patching` object** (shape under discussion, see below).

**Why**

- **The instance never patches itself.** Anvil reads the latest AL2023 image
  once and ignores newer ones, so a new release never replaces the instance
  unexpectedly. AL2023 also
  [locks each instance to the release it booted with](https://docs.aws.amazon.com/linux/al2023/ug/deterministic-upgrades-usage.html):
  a plain `dnf upgrade` finds nothing. Without action, an instance runs its
  launch-day OpenSSL and kernel forever.
- **Silent is the real problem.** Whether to patch by replacing the instance
  or in place depends on what runs on it (stateless worker vs a database on
  disk), which Anvil can't know. So Anvil doesn't choose, but it never lets
  the instance fall behind without saying so.
- **Replacing an instance wipes its root volume.** Automatic replacement as a
  default would destroy data on stateful instances. A snapshot before
  replacement was considered and rejected: nothing restores it, writes after
  the snapshot are lost, and restoring the old root brings back the unpatched
  OS. The safe pattern is keeping data on a separate volume that moves to the
  new instance (see the data-volume item).
- **AWS's guidance:** patch on a schedule; prefer replacing instances with a
  fresh, tested image ([AL2023 update best practices](https://docs.aws.amazon.com/linux/al2023/ug/updating-best-practice.html));
  use SSM Patch Manager for long-lived instances.

##### The `patching` object

```ts
patching: { method: 'scan',    schedule: { cron: '0 3 ? * SUN *', timezone: 'Australia/Sydney' } }
patching: { method: 'inPlace', schedule: { cron: '0 3 ? * SUN *', timezone: 'Australia/Sydney' }, reboot: 'ifNeeded' }
patching: { method: 'replace' }
```

| `method`  | Does                                                                                                 | Needs                                                                                                    |
| --------- | ---------------------------------------------------------------------------------------------------- | -------------------------------------------------------------------------------------------------------- |
| `scan`    | Patch Manager reports missing patches on the schedule; changes nothing                               | `ssm`, a route to the package repos                                                                      |
| `inPlace` | Patch Manager installs approved patches on the schedule; `reboot: 'ifNeeded'` (default) or `'never'` | same                                                                                                     |
| `replace` | Follows the newest AL2023 image; the next deploy after a release replaces the instance. No schedule  | the default AMI (without `storage.data`, preview warns the root disk is lost; see "`stateless` dropped") |

`method` rather than `amiUpdates`: two of the three don't change the AMI.
To verify before building `inPlace`: how Patch Manager handles AL2023's
release lock.

##### Standard schedule shape (all of Anvil)

```ts
schedule: { cron: '0 3 ? * SUN *', timezone: 'Australia/Sydney' }
```

Decided as the one schedule shape for every Anvil component from now on: AWS
six-field cron, plus an IANA timezone so "3 a.m." means local time. Follow-up (low priority):
move ComplianceScanner (`schedule`/`cron`/`timezone`) and DSQL backup
(`scheduleExpression`/`scheduleTimezone`) onto it.

---

#### 2a. `inPlace` and `scan` on AL2023 (decided 2026-12-18)

Follows from the research on AL2023's release lock (Research summary).

**Decision:** `patching: { method: 'inPlace' }` runs
`dnf upgrade --releasever=latest -y` through SSM Run Command
(`AWS-RunShellScript`) on the patching schedule, not Patch Manager's
`AWS-RunPatchBaseline`. With `reboot: 'ifNeeded'` it reboots only when
`/run/smart-restart/reboot-hint-marker` exists; with `'never'` it leaves the
hint for the user. Consequences:

- The box moves to the newest AL2023 release each run (all updates in that
  release, as AWS recommends for fleet consistency), not just security fixes.
- The instance needs network access to the AL2023 repositories (served from
  S3: NAT, or an S3 gateway endpoint) and no Patch Manager S3 buckets.
- The `patching` policy for `inPlace` shrinks to what Run Command needs over
  `ssmmessages`; exact list to **test**.
- **`scan` (decided):** Patch Manager's scan (`AWS-RunPatchBaseline`,
  Scan only) **plus** a release check (`dnf check-release-update`) on the same
  schedule. A box on an older release counts as behind even when the scan
  says compliant. Proposed (to confirm): the release check is written as a
  custom compliance item (`ssm:PutComplianceItems`, type `Custom:AL2023Release`)
  so both show in one Systems Manager compliance view. Needs the Patch
  Manager scan permissions and S3 buckets listed above. `check-release-update`
  misreported before 2023.10.20260120; instances older than that need the
  plugin updated first. Nothing is installed.

---

#### 3. SSM: what the instance may do, and who may connect

**Applies to:** Ec2Instance.

**Decision**

```ts
ssm: {
  enabled: true;
}
```

- **`enabled: true` follows AWS's least-privilege guidance for the instance.**
  The instance role gets a minimal, Anvil-written policy:
  `ssm:UpdateInstanceInformation` and the four `ssmmessages` channel actions
  (`CreateControlChannel`, `CreateDataChannel`, `OpenControlChannel`,
  `OpenDataChannel`). **Not** `AmazonSSMManagedInstanceCore`.
- **Who can connect is the user's responsibility.** Anvil gives no person
  access. Whoever connects needs the permissions in their own AWS credentials.
- Preview warns when the instance has no path to SSM (no `nat`, no SSM
  endpoints granted).
- `patching` (`scan`/`inPlace`) adds the extra SSM actions it needs and
  requires `ssm.enabled` (preview error otherwise; never turned on silently).
- `orgPermissionSets` is **not** added now: the Org component isn't available
  yet. See "Later" below.

Docs for users:

> `ssm.enabled` lets the instance's SSM agent connect to Systems Manager. It
> doesn't let any person open a session: that comes from the credentials you
> connect with, and setting them up is up to you. They need:
>
> - `ssm:StartSession` on the instance and on the
>   `SSM-SessionManagerRunShell` document, ideally with the condition
>   `ssm:SessionDocumentAccessCheck = true`;
> - `ssm:TerminateSession` and `ssm:ResumeSession` on your own sessions
>   (`arn:aws:ssm:*:*:session/${aws:userid}-*`).
>
> Admin credentials already have these. Anyone allowed `ssm:SendCommand` on
> the instance can also run commands on it, so treat both actions as shell
> access when you hand out permissions.

**Why**

- **The managed policy is too broad.** `AmazonSSMManagedInstanceCore` lets the
  instance read every SSM parameter in the account; a compromised box could
  read other apps' secrets. AWS documents a
  [session-only policy](https://docs.aws.amazon.com/systems-manager/latest/userguide/getting-started-create-iam-instance-profile.html)
  instead.
- **Anvil can't grant to people.** People arrive through Identity Center roles,
  IAM users or a company SSO, which an App doesn't own, so connecting is
  scoped by the user's own permissions.
- **`SendCommand` is called out** because Run Command executes code on the
  instance without a session.

##### Later: `orgPermissionSets` (once the Org component exists)

Notes only; not built.

```ts
ssm: { enabled: true, orgPermissionSets: ['paymentsOncall'] }
```

- Means **only** those Org permission sets may connect, `admin` included
  unless listed. Break glass exempt.
- Tags the instance `anvil:session:restricted = true` and
  `anvil:session:<set> = true`; Org enforces with a baseline SCP
  (`restrictInstanceSessions` in `contributing/design/org/06-guardrails.md`) denying
  `ssm:StartSession` and `ssm:SendCommand` on restricted instances unless
  tagged for the caller's set, and gives its permission sets the matching
  Allow. Only Anvil's deploy role may change `anvil:session:*` tags.
- Only instances that set it are affected, so the SCP can be baseline-on.
- Named `orgPermissionSets` because it does nothing without an Anvil Org;
  an App without `org` gets a preview warning.
- Groups: IAM can't see identity-provider groups, and groups sharing a
  permission set share one role. Group-level access = give the group its own
  permission set. Tag-based access on an identity-provider attribute (`team`)
  is a possible later option.
- To verify: the tag condition on the document ARN; SCP size per managed set.

---

#### 4. `grantStartStop` and account-wide reads

**Applies to:** Ec2Instance grants; the grant system; Ec2Instance gets a
`permissions` field.

**Decision**

- `instance.grantStartStop(target)` gives **only** `ec2:StartInstances` and
  `ec2:StopInstances` on that instance's ARN. `ec2:DescribeInstances` comes out.
- **No `grantDescribe`.** A caller that needs to list instances adds
  `ec2:DescribeInstances` to its own `permissions`, with a justification.
- **Ec2Instance gets `permissions`**, Lambda's field with three improvements
  (Lambda should get the same later, as its own change):

```ts
permissions: [
  {
    actions: ['route53:ChangeResourceRecordSets'],
    resource: 'arn:aws:route53:::hostedzone/Z123ABC',
  },
  {
    actions: ['cloudwatch:PutMetricData'],
    resource: '*',
    justification: 'PutMetricData has no resource-level permissions',
  },
  { effect: 'Deny', actions: ['s3:DeleteObject'], resource: '*' },
];
```

| Field                         | Rule                                                                                                                                   |
| ----------------------------- | -------------------------------------------------------------------------------------------------------------------------------------- |
| `actions`, `resource`, `path` | As Lambda                                                                                                                              |
| `effect`                      | `'Allow'` (default) or `'Deny'`; Deny is always accepted                                                                               |
| `justification`               | Required when an Allow has a wildcard action (`s3:*`) or resource (`*`, `bucket*`). Printed at preview and kept as the statement's Sid |
| Placement                     | One inline policy on the instance role, named so reordering entries replaces nothing (Lambda's `-perm-<index>` naming does)            |

Use a grant when the resource is an Anvil component; `permissions` is for AWS
services Anvil doesn't wrap. Item 1's credential pinning covers these too.

##### The grant rule (for `scripts/grants/types.ts` docs)

> A grant on X gives access only to X. It may include an action AWS only
> accepts on `*` only when the grant can't work without it, that action gives
> no access by itself, and the config says why (`unscopedReason`).

`ecr:GetAuthorizationToken` in `grantPull` passes. `ec2:DescribeInstances` in
`grantStartStop` fails, and a `grantDescribe` fails by definition.

**Why**

- **`DescribeInstances` can't be scoped.** AWS only accepts it on `*`, so it
  lists every instance in the account and region: IPs, tags, roles, security
  groups. A compromised scheduler would get a map of all compute.
- **Start and stop don't need it.** The calls return the instance's state;
  the instance's IP is already an output.
- **A grant must do what it reads as.** `box.grantDescribe(tool)` reads as
  "describe this box" but would cover every instance. Account-wide reads go in
  the caller's `permissions`, where the `*` is written out and justified.

**`grantStartStop` stays.** It is for _other_ things (a scheduler, an internal
tool's "start" button, a queue-driven wake-up) to start and stop one
instance; the instance itself never needs it (it can shut itself down from
the OS, and a stopped instance can't start itself). It's opt-in so a
compromised function can't switch off other boxes. A built-in
`runSchedule: { start, stop }` (EventBridge Scheduler calling EC2 directly)
was discussed and not adopted for now; it remains a cost idea.

---

#### 5. Secrets in `userData`

**Decision**

Docs only. Keeping secrets out of `userData` is the user's responsibility;
Anvil doesn't detect or warn.

Docs for users:

> `userData` is not secret. Anyone with basic EC2 read access can fetch it
> (`ec2:DescribeInstanceAttribute`, included in read-only access), any process
> on the instance can read it from the metadata service, and it is stored in
> Pulumi state. Never put passwords, API keys or tokens in it. Store them in
> Secrets Manager or Parameter Store, give the instance `permissions` for that
> one secret, and fetch it at boot:
>
> ```ts
> permissions: [{ actions: ['secretsmanager:GetSecretValue'], resource: dbSecretArn }],
> userData: '#!/bin/bash\nDB_PASSWORD=$(aws secretsmanager get-secret-value --secret-id prod/db --query SecretString --output text)\n',
> ```

**Why**

- Detecting secrets reliably in free-form scripts isn't possible: pattern
  matching misses real secrets and flags harmless lines, and keeping it
  accurate would be endless work for little gain.
- AWS's guidance is the same everywhere: don't put secrets in user data. Clear
  docs with a working pattern cover it.

---

#### 6. Disk encryption key

**Decision**

Optional `encryption`, exactly one of two fields:

```ts
encryption: {
  kmsKeyArn: key.arn;
} // bring your own customer-managed key
encryption: {
  createKey: true;
} // Anvil creates a customer-managed key for this instance
// omitted: the AWS-managed aws/ebs key (encrypted, free, the default)
```

- Setting both, or neither (`encryption: {}`), fails preview.
- Applies to the root volume, and to the data volume when that exists.
  Snapshots inherit the key.

Details to confirm (filled in during review):

- **Created key:** symmetric, automatic rotation on, alias
  `alias/anvil/<stage>/<name>`, key policy allowing the account (so IAM
  decides) and nothing cross-account. Deleting it schedules deletion with
  the 30-day maximum window; the component is already protected, and Org's
  `protectKmsKeys` covers Prod/NonProd.
- **Permissions:** EBS uses the key through grants EC2 creates for the
  deployer at launch; the instance role needs no KMS permissions.
- **Changing the key on an existing instance replaces the root volume**,
  so the instance is replaced: preview must say so plainly (same data-loss
  risk as `patching: replace`).
- **Cost:** about $1 a month per created key (rotation may add a little);
  BYO adds nothing.

**Why**

- `aws/ebs` already encrypts at rest and passes EC2.3, so the default stays.
- A customer-managed key is what lets you control the key policy, share
  encrypted snapshots and AMIs with another account (cross-account backups),
  meet auditors who require customer-managed keys, and revoke access by
  disabling the key.
- BYO for organisations that manage keys centrally; `createKey` for everyone
  else, so they don't have to create a key themselves.

Follow-up: Bucket and Lambda use `encryption: 'kms'` (a string, meaning AWS's
managed key on Bucket). Consider aligning them on this object shape.

Named `createKey` rather than `enableKms`: the disk is already KMS-encrypted
by default (`aws/ebs`), so "enable KMS" would wrongly suggest it isn't.

---

#### 7. Public IP

**Decision**

**No `publicIp` field.** A public IPv4 address is only possible through the
hatch:

```ts
hatch: {
  ec2Instance: {
    associatePublicIpAddress: true;
  }
}
```

- Anvil always sets `associatePublicIpAddress: false` otherwise, overriding
  subnets that auto-assign public IPs (the default VPC's do).
- When the hatch turns it on, preview warns every time: Security Hub EC2.9,
  and that item 1's credential pinning can't cover a public IP that changes
  on stop/start.
- For item 0's checks, a hatch public IP counts as a route to the internet,
  so `nat: { enabled: true }` doesn't fail on a public subnet without NAT
  (with the warning above).
- The `publicIp` output stays, documented as empty unless the hatch sets one.

**Why**

- AWS's guidance is private subnets with no public IPv4 (EC2.9), reaching the
  internet through NAT or endpoints. Anvil doesn't recommend it either.
- A public address leaves the instance one mistaken inbound rule away from
  the internet, and its credentials can't be pinned by IP.
- The usual reason for it, outbound access without paying for NAT, is a cost
  trade-off the user can still make, deliberately, through the hatch.

Kept in the hatch after weighing a justified field
(`publicIp: { enabled, justification }`): a public IP stays an undocumented
override rather than a feature, accepting that Anvil special-cases that one
hatch key for its warning, the `nat` check and pinning.

---

#### 8. Account-wide settings (accounts without an Anvil Org)

**Decision**

**Warnings only.** When an App deploys an Ec2Instance, preview reads the
account's settings in that region (read-only calls) and warns about any that
are off, naming the AWS check and the fix:

| Setting                                               | AWS check |
| ----------------------------------------------------- | --------- |
| EBS encryption by default                             | EC2.7     |
| Snapshot block public access                          | EC2.1     |
| AMI block public access                               |           |
| Instance metadata defaults (IMDSv2 for new instances) | EC2.8     |
| Serial console access off                             |           |

- Once per deploy, not per instance. If the deployer can't read a setting,
  it's skipped quietly.
- Anvil never changes these from an App: several projects can share an
  account, so no App can own account-wide state (and a destroy must not turn
  them off for everyone).
- Enforcement belongs to the Anvil Org (declarative policies and SCPs:
  `ebsDefaultEncryption`, `snapshotBpa`, `amiBpa`, `serialConsoleOff`,
  `imdsV2`). An App linked to an Org reports them as enforced by Org instead
  of warning.

**Why**

Anvil's own instances are already encrypted and IMDSv2-only; these settings
protect everything else in the account (console-created volumes, snapshots
made later). They're account-wide, so they belong to whoever owns the
account: the Org, or the account's owner acting on the warning.

---

#### 9 + 10. Storage: root size, data volume, backups

**Decision**

`rootVolumeSize` is replaced by a `storage` object:

```ts
storage: {
  root: { size: 30 },                              // GiB; default the image's size (8 for AL2023)
  data: { size: 50, onDestroy: 'snapshot' },       // optional; survives replacement
  backup: { schedule: { cron: '0 2 * * ? *', timezone: 'Australia/Sydney' }, retention: 14 },  // optional; days
}
```

**Both disks:** gp3, encrypted with item 6's key, tagged `Name` and
`ManagedBy`. IOPS/throughput via the hatch.

| Rule                                                                             | Why                                                                                                                                                         |
| -------------------------------------------------------------------------------- | ----------------------------------------------------------------------------------------------------------------------------------------------------------- |
| Preview fails below the image's size (root) or 1 GiB (data), or above 65,536 GiB | AWS limits, caught before deploy ([gp3 max 64 TiB](https://aws.amazon.com/about-aws/whats-new/2025/09/amazon-ebs-size-provisioned-performance-gp3-volumes)) |
| Preview fails on a shrink: `storage.data can't shrink (50 → 30 GiB)`             | EBS can't shrink; otherwise an AWS error or a data-losing replacement                                                                                       |
| Growing is in place, no reboot; docs show growing the filesystem                 | The space doesn't appear until the filesystem grows                                                                                                         |
| Docs: the 6-hour rule                                                            | AWS refuses a second change to a volume [within 6 hours](https://docs.aws.amazon.com/ebs/latest/userguide/ebs-modify-volume.html)                           |

**Data disk:**

- Outlives the instance. On replacement: stop the old instance, detach,
  attach to the new one (a few minutes of downtime).
- Always attached as `/dev/sdf`. On AL2023, `amazon-ec2-utils` links that name
  to the NVMe device (to verify on a real instance). Not found by volume ID:
  `userData` can't reference its own component's outputs.
- Tied to one Availability Zone: changing `vpc.subnetId` to another AZ fails
  preview.
- **Formatting and mounting are the user's job** (no script injection). Docs
  give a `userData` snippet that formats only an empty disk and mounts it on
  every boot.
- `onDestroy`: `'snapshot'` (default; final snapshot, then delete, like RDS),
  `'retain'` (kept detached, outside state) or `'delete'`. Preview states the
  kept snapshot and its rough monthly cost.

**Backups:** AWS Backup (was DLM; see G6) on the standard `{ cron, timezone }`
schedule; `retention` in days; backs up the data disk, or the root when
there's none. Storage is incremental, at the EBS snapshot rate.

**Patching:** `patching: { method: 'replace' }` is allowed with or without
`storage.data`; without it, preview warns that root disk contents are lost
(see "`stateless` dropped").

**Why**

- Replacement (patching by `replace`, a key change) wipes the root disk.
  Keeping data on its own disk is AWS's pattern for patching by replacing
  instances, and makes `replace` safe for stateful boxes.
- A shrink or AZ move can't work in EBS; failing at preview beats failing at
  AWS or losing data.
- A final snapshot by default means an accidental destroy is recoverable.

---

#### 11. Letting other things connect to the instance: `grantNetworkAccess`

**Decision**

```ts
db.grantNetworkAccess(api, { ports: [5432] });
```

- Uses Anvil's existing one-way security-group pattern (as VPC endpoint
  grants and DSQL): inbound on the instance's SG **from the target's SG
  only**, and the matching outbound on the target's SG, on those ports.
  Nothing in reverse; nobody joins another's SG. Rules described
  `Anvil grant: <target> to <instance> on tcp <port>`.
- Any target with a security group (a Lambda in a VPC, another
  Ec2Instance, ...). Lambdas can't be destinations: they're invoked through
  AWS's API, not over a port.
- Default SG quota: 60 inbound rules, so 60 distinct consumers per instance.
- **Ports: declared on the instance, required on every grant, and a grant's
  ports must be a subset of the instance's.**

  ```ts
  const app = new anvil.aws.Ec2Instance('app', { ..., ports: [8080, 9090] });
  app.grantNetworkAccess(api,     { ports: [8080] });   // ✅ subset
  app.grantNetworkAccess(opsTool, { ports: [9090] });   // ✅ subset
  app.grantNetworkAccess(api);                          // ✗ ports is required
  app.grantNetworkAccess(debug,   { ports: [22] });     // ✗ 22 isn't one of app's ports [8080, 9090]
  ```

  Instance `ports` creates nothing on its own (no rule, nothing on the box);
  it is the list grants may draw from. A grant on an instance with no
  `ports` fails preview. Every rule traces to a grant that names its port,
  and a stray port (e.g. 22, a way around SSM) can't be opened without
  changing the instance's declared list, which shows in review.

- No CIDR-based ingress for now; add it only for a real case (VPN, peering).

**Why**

- An instance is the first Anvil compute that can be a destination (it runs
  servers). Without this, users would add raw ingress rules against
  `securityGroupId`, bypassing grants.
- AWS recommends allowing traffic from specific security groups rather than
  IP ranges ([SEC05-BP02](https://docs.aws.amazon.com/wellarchitected/latest/framework/sec05-bp02.html)).
- **Named `grantNetworkAccess`, not `grantConnect`:** on DSQL, `grantConnect`
  is IAM (`dsql:DbConnect`) plus network. Here it is network only; the
  software on the box does its own authentication. The name matches
  `grantEndpointAccess`.

---

### Dev experience

#### DX 1. Changing `instanceType` across architectures

**Decision**

**Fail at preview, with guidance.** When `instanceType` moves between
Graviton (arm64) and x86_64 on an instance using the default image, preview
fails and explains:

```
✗ app.instanceType: t4g.small → t3.small changes architecture (arm64 → x86_64).
  That needs a new image, which replaces the instance (and wipes its root disk).
  To do it, set ami to an x86_64 image explicitly.
```

Anvil never replaces the instance on its own for this. Changes within one
architecture (t4g → m7g) are unaffected. With a pinned `ami`, the same check
applies when Anvil can tell the image's architecture.

**Why**

- AWS can't change an instance's architecture in place; it always needs a new
  image and a new instance. Today the deploy fails at AWS with an unhelpful
  error.
- Replacing an instance is the user's explicit decision, not something Anvil
  infers from a type change.
- To check when building: how the component sees the previous architecture,
  given `ami` is ignored after creation (e.g. an architecture tag on the
  instance).

#### DX 2. `instanceType` validation

**Decision**

Left as a free string. Choosing an instance type, and one offered in the
subnet's Availability Zone, is the user's responsibility; AWS validates at
deploy. (The only check stays the existing "has a dot" format check.)

#### DX 3. Which subnet: hash spread by default, `subnetId` optional

**Decision**

- **Default:** with `privateSubnetIds` (e.g. `...vpc.network`), Anvil picks the
  subnet by a hash of the instance's name, so different instances tend to
  land in different Availability Zones. Once created, the instance stays in
  that subnet (`subnetId` ignored for changes, like the default image), so a
  Vpc change (e.g. 2 → 3 zones) never moves a box or strands its data disk.
  Preview shows the result: `app → private subnet in ap-southeast-2b`.
- **Pick:** `subnetId` (optional) places it explicitly, e.g.
  `subnetId: vpc.privateSubnetIds[1]`, resolved in the same deploy (no
  deploy-first lookup). Changing it later is an explicit move: it replaces
  the instance, with the storage rules applying.
- **No guarantee of spread:** each instance is built independently, so two
  can hash to the same zone (about 1 in 3 with two instances and three
  zones). Docs: set `subnetId` when separate zones matter. Several identical
  boxes kept balanced across zones is the job of a future group component
  (Auto Scaling group), not of hashing.

**Why**

AWS's reliability guidance is to spread across Availability Zones (REL10-BP01);
the previous default (always the first subnet) put every instance in one zone.
A hash gives a likely spread for free and is stable per name; staying put
after creation follows the same pattern as the default image.

#### DX 4. Outputs

**Decision**

Add `subnetId`, `availabilityZone`, `dataVolumeId` (empty without
`storage.data`) and `kmsKeyArn` (the created or passed key; empty with
`aws/ebs`) to the existing `instanceId`, `arn`, `privateIp`, `publicIp`,
`roleArn`, `roleName`, `securityGroupId`.

```ts
const app = new anvil.aws.Ec2Instance('app', { vpc: { vpcId: vpc.vpcId, subnetId: db.subnetId }, ... });
new aws.cloudwatch.MetricAlarm('db-disk', { dimensions: { VolumeId: db.dataVolumeId }, ... });
ctx.export('dbZone', db.availabilityZone);
```

**Why**

Each is something the component creates or chooses. `subnetId` places a box
next to another without guessing what the hash picked; `availabilityZone`
shows where it landed; the volume and key IDs are needed for alarms, manual
snapshots and cross-account key policies without copying IDs from the console.

#### DX 5. SSM without NAT

**Decision**

Kept as is: create the `ssm`, `ssmmessages` and `ec2messages` endpoints with
`VpcEndpoint` and open each with `grantEndpointAccess`. More lines, but every
endpoint and rule is explicit. No Vpc endpoint presets or instance shortcut.

Docs should show the six lines, and say:

- Three interface endpoints cost about $7.30/month each **per zone**
  (≈ $44/month across two zones), more than a NAT gateway. Use them when the
  box must have no internet route.
- Pass a single subnet to `VpcEndpoint` to place an endpoint in one zone
  (≈ $22/month for the three). Boxes in other zones still reach it through
  private DNS (small cross-zone charge), but SSM depends on that one zone.
- Preview already warns when `ssm.enabled` has no path to SSM.

---

#### DX housekeeping (no decision needed)

- README "Allowing all outbound" lists Lambda, VPC endpoint and DSQL endpoint
  only; add EC2 instance.
- The original design said "not yet deployed"; Zeb deployed and
  tested it on 2026-12-15.
- Go: `anvil.Ec2InstanceTarget(name, inst)` wrapper, same pattern as Lambda.

---

### Cost

#### Cost 1. `instanceType` is required

**Decision**

No default (previously `t4g.nano`). Preview fails without it:
`✗ app.instanceType is required, e.g. 't4g.small'`.

**Why**

- `t4g.nano` has 0.5 GiB of memory: enough for the OS and SSM agent, not for
  Node, Postgres or Docker, so the default only suited demos.
- The instance type is the biggest cost decision on a box and the user's
  choice (DX 2); writing it down makes every box's size visible in review.
- No default means an Anvil upgrade can never resize existing boxes.

#### Cost 2. CPU credits

**Decision**

As the PR: `standard` on burstable types (t2, t3, t3a, t4g), so cost stays
flat; `unlimited` only through the hatch
(`hatch: { ec2Instance: { creditSpecification: { cpuCredits: 'unlimited' } } }`).
No top-level field. Docs add: if a burstable box runs at full CPU, move to a
non-burstable type (e.g. `m7g`) rather than turning on `unlimited`.

**Why**

AWS launches t3/t4g as `unlimited`, which bills sustained CPU above baseline
(about $0.04/vCPU-hour on t4g); a busy `t4g.small` could add ~$46/month
unnoticed. It's a niche setting, so the hatch is enough.

#### Cost 3. Spot

**Decision**

```ts
spot: {
  enabled: true,
  onInterruption: 'stop',   // 'stop' (default) | 'hibernate'
  maxPrice: 0.01,           // optional, USD/hour; default: on-demand price as the cap
}
```

- Always a persistent Spot request (what makes stop/hibernate work).
- `hibernate`: preview checks the root volume can hold the instance's memory
  plus the OS; instance type and AL2023 support to verify.
- **No `'terminate'`:** a persistent request would launch a replacement with a
  new instance ID outside Pulumi, leaving state that doesn't match.
- `maxPrice` optional; AWS recommends leaving it unset (a low cap means more
  interruptions). Preview may warn when the cap is below the current Spot price.
- Preview always notes: `Spot: AWS can stop it with 2 minutes' notice; it
restarts when capacity returns.`
- Docs: good for stateless workers, batch and dev boxes, not for anything that
  must stay up; a single instance can't fall back to another type (a group
  component can); choose less popular types for better capacity.

**Why**

Spot is often 60–90% cheaper, the biggest cost lever on EC2. With stop or
hibernate on interruption, an interruption means downtime, not data loss.
`enabled` keeps the shape consistent with `nat` and `ssm`.

#### Cost 4. Detailed monitoring

**Decision**

As the PR: top-level `detailedMonitoring: true`, opt-in (off by default).
One-minute CloudWatch metrics instead of five, about $2.10 per instance per
month. Kept as a field (not the hatch) because its name says what it does.

#### Cost 5 / Scaling. `scaling` on Ec2Instance

**Decision**

`Ec2Instance` takes an optional `scaling` field. When set, the component
builds a launch template and an Auto Scaling group instead of a single
instance; everything else in the config keeps its meaning where it can.

```ts
scaling: { min: 2, max: 6, cpuTarget: 60 }   // target tracking on average CPU
scaling: { min: 2, max: 2 }                  // fixed size, no policy
```

Rules (proposed, to confirm):

| With `scaling`                                                                                     | Behaviour                                                                                                                        |
| -------------------------------------------------------------------------------------------------- | -------------------------------------------------------------------------------------------------------------------------------- |
| Placement                                                                                          | Uses every subnet in `privateSubnetIds` (balanced across zones); `subnetId` makes a single-zone group (preview warns)            |
| `storage.data`                                                                                     | Preview error: one disk can't attach to several boxes. `storage.root` and `backup` (root) are fine                               |
| `grantStartStop`                                                                                   | Preview error: no single instance to start or stop                                                                               |
| `grantNetworkAccess`, grants, `permissions`, `ssm`, `nat`, `cidrs`, `encryption`, `pinCredentials` | Unchanged: the whole group shares one role and one security group                                                                |
| `patching: replace`                                                                                | Done as an instance refresh: rolling, one box at a time                                                                          |
| `patching: scan / inPlace`                                                                         | Unchanged: SSM targets every box in the group                                                                                    |
| `spot`                                                                                             | Interruption means AWS terminates and the group replaces the box (`onInterruption` not allowed)                                  |
| Outputs                                                                                            | `instanceId`, `privateIp`, `subnetId`, `availabilityZone`, `dataVolumeId` empty; adds `autoScalingGroupName`, `launchTemplateId` |
| Architecture change                                                                                | Same preview error as DX 1                                                                                                       |

Without `scaling`, nothing changes. Scaling up stays a type change, shown
in preview as a stop/start.

**Both shapes (decided):** inline `scaling` for the simple case, and a
separate `AutoScalingGroup` component that references an `Ec2Instance` as its
machine definition, so one definition can back several groups (e.g. blue/green
or per-environment). The reference always points group → instance
(`ctx.ref<anvil.aws.Ec2Instance>('web-box')` works); instance → group would be
a cycle, because AWS needs the launch template before it can create the
group. A plain `scaling: { autoScalingGroupName }` covers groups Anvil
doesn't manage (BYO). Details of each are being designed next.

##### Scaling 1: inline `scaling` (decided)

```ts
scaling: {
  min: 1,
  max: 3,
  cpuTarget: 60,                       // optional: target tracking on average CPU
  schedules: {                         // optional
    start: { cron: '0 7 ? * MON-FRI *',  timezone: 'Australia/Sydney' },   // back to min/max
    stop:  { cron: '0 19 ? * MON-FRI *', timezone: 'Australia/Sydney' },   // down to 0
  },
}
```

- `min`, `max` required; `min == max` without `cpuTarget` is a fixed size.
  Desired count isn't a field: AWS manages it, Anvil ignores its drift.
- `schedules.start` and `schedules.stop` go together; one alone fails preview.
- With schedules, a deploy never changes the current size; new `min`/`max`
  apply at the next `start`, and preview says so (so a deploy at 9 p.m.
  doesn't start boxes overnight).
- The single-box rules in the table above apply (data disk and
  `grantStartStop` rejected, spot replaced not stopped, rolling `replace`,
  shared role and security group, single-box outputs empty).

##### Scaling 2: `AutoScalingGroup` (decided so far)

> **Superseded in part:** the group takes plain values, not an `Ec2Instance`
> (`instance: webBox` is gone), and its size settings are top-level. See
> "AutoScalingGroup inputs" and "AutoScalingGroup shape: flat" below.

Named `AutoScalingGroup` (was `InstanceGroup`): it creates an AWS Auto Scaling
group, and Anvil names components after the AWS service.

```ts
const webBox = new anvil.aws.Ec2Instance('web-box', {
  vpc: { ...vpc.network, nat: { enabled: true } },
  instanceType: 't4g.small',
  ports: [8080],
});
const webBlue = new anvil.aws.AutoScalingGroup('web-blue', {
  instance: webBox,
  scaling: { min: 2, max: 6, cpuTarget: 60 },
});
```

1. **Definition only.** An `Ec2Instance` referenced by a group is just the
   settings (a launch template); it runs no box of its own.
2. **Per-group role and security group.** Each group gets its own, so blue
   and green (or web and batch) are separated. Grants and `grantNetworkAccess`
   target the group (`db.grantNetworkAccess(webBlue, …)`); the definition's
   `permissions` are copied to each group's role.
3. **Optional `subnets` override.** Defaults to the definition's
   `privateSubnetIds` (balanced across zones). Preview fails if a subnet is
   outside the definition's VPC and warns when only one zone is used.
   Placement belongs to the group, not the machine.
4. **Conflicts fail preview:** inline `scaling` on a definition that a group
   references; `storage.data` on a definition used by a group.

5. **No `template` flag.** Creating an instance component means the user
   wants it deployed; scaling is an option for how. A definition is
   settings-only while a group references it; if the last group is removed,
   it deploys as a box, and preview shows the `+ instance`. Pointing a group
   at a running box shows it being replaced in preview (and protect-by-default
   blocks deleting it).
6. **Inline `scaling` and a group are mutually exclusive:** an instance with
   `scaling` set can't be referenced by an `AutoScalingGroup` (preview error).

##### Scaling 3: `deployment` (decided)

Top-level `deployment` field on `Ec2Instance` (with `scaling`) and on the
group component. **Default is no downtime:** new boxes come up before old
ones are removed (AWS instance refresh, min healthy 100%, max healthy 200%).

```ts
deployment: {
  minHealthy: 100,           // default 100: capacity never drops
  maxHealthy: 200,           // default 200: launch new before removing old
  warmup: 300,               // seconds before a new box counts as ready
  checkpoints: [20, 100],    // optional pauses
  checkpointWait: 600,       // required with checkpoints
  rollback: true,            // default true
}
```

- Cost: during a rollout the group briefly runs up to double its boxes
  (e.g. 6 extra `t4g.small` for ~10 minutes, cents). Preview shows it.
- Lower `minHealthy` / `maxHealthy` to roll in place and avoid the extra boxes.
- Without a load balancer "healthy" means booted, not working: preview warns;
  checkpoints are the safety until a load balancer component exists.
- On a single instance (no scaling) `deployment` fails preview: a single box
  is replaced, not rolled.
- To verify on AWS: whether a 200% refresh can exceed the group's `max`, and
  the account vCPU quota during a double-size rollout.

##### Naming

Stays flat: `anvil.aws.Ec2Instance` and `anvil.aws.AutoScalingGroup`, like
every other component. Service namespaces (`anvil.aws.ec2.Instance`) were
considered and left; any move would be one coordinated rename of all
components, not part of this PR.

##### Scaling 4: existing Auto Scaling groups (`import`)

> **Superseded:** `import` was dropped. See "AutoScalingGroup: no import" below.

```ts
new anvil.aws.AutoScalingGroup('web', {
  instance: webBox,
  scaling: { min: 2, max: 6 },
  import: 'legacy-web-asg',
});
```

- Anvil takes full ownership through Pulumi import. On the first deploy,
  preview shows every setting it will change (launch template, sizes, tags);
  the template change rolls out with the no-downtime default.
- The previous tool (e.g. Terraform) must stop managing it first; docs say so.
- Removing it from Anvil later deletes the group, like any imported resource.
- Not supported: attaching by name while someone else owns the group (the two
  tools would fight over the launch template on every deploy). The cutover
  path (new group, shift traffic, delete the old) also works.
- `import` is the standard field name for taking over existing resources
  across Anvil (e.g. Vpc later: `import: 'vpc-0abc…'`, replacing the planned
  `importVpcId`).

##### AutoScalingGroup inputs (decided 2026-12-18)

`AutoScalingGroup` takes plain values and ARNs like every other Anvil component, never another component (`instance: webBox` is gone).
To reuse settings across groups, share a plain object (`const web = { instanceType, vpc: { ...vpc.network }, ... }`) and spread it.

**Why:** the provider can't read another component's inputs, and an Ec2Instance can't know at creation that a later group will point at it, so "referenced instance becomes settings only" can't be built. Values also match how every other component is wired.

##### AutoScalingGroup shape: flat (decided 2026-12-18)

Size settings (`min`, `max`, `cpuTarget`, `schedules`, `fallbackTypes`, `drain`, `maxLifetime`) sit at the top level of `AutoScalingGroup`, not under `scaling`. Machine, network and access settings use the same names as `Ec2Instance`, so a shared const spreads into both.

**Why:** the component is the group, so `scaling: {}` would only repeat its name; the size reads straight off each group.

##### AutoScalingGroup: no import (decided 2026-12-18)

`import` is dropped. Pulumi's import option fails unless the program's inputs match the existing group exactly, and Anvil's defaults (its own launch template, sizes, rollout settings, tags) almost never match a hand-built group.

**Moving from an existing group (replace and switch):**

1. Add an `AutoScalingGroup` next to the old group; it builds its own launch template, role and security group.
2. Move traffic over: point the load balancer target group, DNS or callers at the new group, and grant it what the old one had (`bucket.grantRead(group)`, `grantNetworkAccess`).
3. Scale the old group to 0, check nothing breaks, then delete it by hand.

**Why:** explicit over magic, and replacements must be explicit. Nothing is changed in place, and the old group stays until you remove it.

#### Open item: IMDSv1 through the hatch (decided)

Re-enabling IMDSv1 (`metadataOptions.httpTokens: 'optional'`, or a hop
limit above 1) needs a written justification:

```ts
imdsV1: { justification: 'vendor agent v3 only supports IMDSv1; removal tracked in OPS-412' },
hatch: { ec2Instance: { metadataOptions: { httpTokens: 'optional' } } },
```

- Without `imdsV1.justification`, preview fails and names the hatch path.
- With it, preview warns (SSRF credential theft, Security Hub EC2.8) and the
  justification is written to a tag on the instance, so it shows in review
  and in the console.
- Same rule as wildcard `permissions` (item 4): anything that weakens a
  security default is possible, but explicit and written down. An Org
  `imdsV2` guardrail still denies it at deploy.

#### Open item: `stateless` dropped

**Decision**

No `stateless` field. `patching: { method: 'replace' }` is allowed with or
without a data disk. Replacement only happens at deploy, so preview always
shows it first:

```
-/+ worker  replace (new AL2023 image 2023.6.20261210)
  ⚠ root disk contents are lost (no storage.data)
```

With `storage.data`, preview shows the detach and reattach instead. Docs say
plainly that without a data disk `replace` deletes everything on the root.

**Why**

Choosing `method: 'replace'` is already the explicit decision; a second flag
asked the same question twice. And since replacement never happens outside a
deploy, the preview warning catches it at the moment it matters.

### Gap analysis against EC2, Auto Scaling and Security Hub (2026-12-18)

Gone through one by one; each item records its decision.

**Would break**

- **G1. Customer-managed keys with scaling.** Auto Scaling launches
  instances through its service-linked role (`AWSServiceRoleForAutoScaling`),
  which has no access to customer-managed KMS keys. With `encryption:
{ createKey }` or `{ kmsKeyArn }` plus `scaling` or an `AutoScalingGroup`,
  launches fail (`Client.InvalidKMSKey.InvalidState`) unless the key policy
  allows that role and a grant exists. `aws/ebs` needs nothing.
  **Decided (A):** with `createKey`, Anvil adds `AWSServiceRoleForAutoScaling`
  to its own key's policy and creates the grant (creating AWS's Auto Scaling
  service-linked role first if the account doesn't have it: AWS-owned and
  identical everywhere, so not an account setting under item 8). With
  `kmsKeyArn`, Anvil never edits the key; preview warns with the two
  statements to add.
- **G2. `userData` only runs on first boot.** Editing it on an existing
  instance doesn't re-run it, so the change silently does nothing (groups
  are fine: a template change rolls out new boxes, which run it).
  **Decided: leave as is.** A change on a single instance is an update
  (stop/start) that doesn't re-run the script. Docs say plainly that
  `userData` only runs on first boot, and that later changes to a running
  box are made over SSM (session, Run Command or State Manager), which is
  AWS's guidance for long-lived boxes.
- **G3. Group warm-up and health-check grace.** Default instance warmup is
  off by default and AWS "strongly recommends" it for target tracking; the
  API default grace period is 0. Both should follow `deployment.warmup`.
  **Decided:** the group's default instance warmup and health-check grace
  period both follow `deployment.warmup` (default 300 s): one number for
  "a new box needs this long to be ready". A different grace period (mostly
  relevant with a load balancer) goes through the hatch.

**Security and compliance**

- **G4. Session logging.** SSM sessions aren't logged unless the account's
  Session Manager preferences say so (account-wide). If they do (CloudWatch
  Logs or S3, maybe KMS), the instance role needs write access to that log
  destination, so the minimal session policy would break sessions.
  **Decided: opt-in.** `ssm: { enabled, sessionLogging?: { logGroupArn?,
bucketArn?, kmsKeyArn? } }` grants write access to exactly the declared
  destination (and use of the key). Nothing is added unless it's set. Preview
  reads the account's Session Manager preferences (read-only) and **warns**
  (never fails) when the account logs sessions somewhere the instance can't
  write, so an account-level change never blocks deploys.
- **G5. `terminationProtection`** (in the PR, default off) wasn't reviewed.
  Pulumi protect stops `anvil destroy`, not console or API termination.
  There's also stop protection.
  **Decided: keep opt-in** (`terminationProtection: true`, as in the PR).
  No `stopProtection` field (hatch: `disableApiStop`). With `scaling` or a
  group, `terminationProtection` fails preview (Auto Scaling ignores it).
- **G6. Security Hub controls the design touches:**
  - EC2.28 (volumes covered by an **AWS Backup** plan): our `storage.backup`
    uses DLM, so backed-up volumes still fail EC2.28.
    **Decided: `storage.backup` uses AWS Backup** instead of DLM (same API).
    It creates a vault (`aws/backup` key), a plan with the rule, a selection
    for the instance's volumes, and the AWS Backup service role. **Decided
    (testing):** the role gets a scoped inline policy (see Permissions), not
    `AWSBackupServiceRolePolicyForBackup` and `...ForRestores`: those are 294
    actions over 20 services, including `ec2:RunInstances` on `*`,
    `iam:PassRole` to EC2 for any role, and `ec2:DeleteSnapshot` on every
    snapshot. Its trust policy pins `aws:SourceAccount`. It passes
    EC2.28 and falls under the Org `protectBackups` guardrail; EBS storage
    costs the same. Docs: if a company AWS Backup plan already selects the
    volume (e.g. by tag), don't set `storage.backup` too; both plans would
    run and store duplicate recovery points. This replaces DLM everywhere
    items 9–10 mention it.
  - SSM.2 (patch compliance after installation): `inPlace` via `dnf` writes
    no patch compliance, so the instance shows no status.
    **Decided:** `inPlace` finishes with the same check as `scan`: upgrade,
    reboot if hinted (`reboot: 'ifNeeded'`), then Patch Manager scan plus the
    release check. Compliance is recorded (SSM.2 passes) and a failed upgrade
    shows as NON_COMPLIANT. Uses `scan`'s permissions and buckets. With
    `reboot: 'never'` packages count as compliant while the old kernel runs;
    docs say so (a `Custom:RebootPending` item is proposed, not decided).
  - SSM.1 (instances managed by Systems Manager): fails without
    `ssm.enabled`.
    **Decided: keep `ssm` opt-in** (item 3). Docs say SSM.1 fails without
    `ssm.enabled`. Registration-only by default was considered and left.
  - AutoScaling.6 (several instance types across zones): groups have one
    type; ties to Spot fallback types (not designed).
    **Decided:** optional `scaling.fallbackTypes: [...]` on groups (inline
    `scaling` and `AutoScalingGroup`). The definition's `instanceType` comes
    first; on-demand tries types in order (prioritized), Spot uses
    price-capacity-optimized. Preview fails on a different architecture and
    warns when a fallback has more memory/vCPUs (may cost more). Not on single
    instances. Small groups without it still fail AutoScaling.6 (docs).
  - EC2.170 / EC2.181 / EC2.25 (launch templates: IMDSv2, encrypted volumes,
    no public IP): the launch template must carry the same defaults as the
    instance.
    **Requirement (no decision needed):** the launch template carries every
    instance default (IMDSv2 + hop limit 1, encrypted volumes with the chosen
    key, no public IP, tags) and the same hatch/justification rules.
  - Already covered: EC2.3, EC2.7 (warn), EC2.8, EC2.9, EC2.13/14/18/19/53/54
    (no CIDR ingress), EC2.38/45/175 and AutoScaling.10 (tags), AutoScaling.2
    (multi-zone default, warning on single zone), AutoScaling.9 (launch
    templates).

**Groups**

- **G7. Graceful scale-in and Spot.** No lifecycle hooks (finish work
  before a box is terminated), no Capacity Rebalancing (replace Spot boxes on
  AWS's early warning), no mixed instance types for Spot fallback.
  **Decided:** Capacity Rebalancing is on automatically for groups with
  `spot.enabled` (AWS's recommendation; may briefly run up to 10% above
  `max`; preview notes it). Opt-in `scaling.drain: { timeout }` adds a
  termination lifecycle hook and lets the box end it early
  (`autoscaling:CompleteLifecycleAction` on its own group only); docs snippet
  polls `autoscaling/target-lifecycle-state` in instance metadata. On timeout
  AWS continues the termination. A hook can't extend a Spot interruption
  (2 minutes). Mixed types are covered by `fallbackTypes` (G6).
- **G8. Maximum instance lifetime.** Groups can recycle every box after N
  days (e.g. 30), a cheap way to keep boxes fresh alongside patching.
  **Decided: opt-in** `scaling.maxLifetime` in days (minimum 1, AWS's
  limit). Replacements follow `deployment` (no-downtime default) and `drain`.
  Groups with `schedules` scale to 0 at `stop` (boxes are terminated, not
  stopped), so they get fresh boxes every `start` anyway.

**Minor (docs or keep AWS default)**

- Simplified automatic recovery is on by default for supported types;
  don't turn it off; document it.
- OS shutdown (`shutdown -h`) stops rather than terminates (AWS default).
- Stopped instances still pay for their volumes (and EIP); EC2.4 flags
  stopped instances left for long.

---

## Permissions

Every IAM statement the component creates outside grants, as decided above.

| Role                                 | Actions                                                                                                                           | Resource                 | Why it's needed                                            |
| ------------------------------------ | --------------------------------------------------------------------------------------------------------------------------------- | ------------------------ | ---------------------------------------------------------- |
| Instance role                        | Deny `*` unless from the instance's VPC or a NAT public IP                                                                        | `*`                      | Credential pinning (1)                                     |
| Instance role (`ssm.enabled`)        | `ssm:UpdateInstanceInformation`, `ssmmessages:CreateControlChannel`, `CreateDataChannel`, `OpenControlChannel`, `OpenDataChannel` | `*`                      | Session Manager without `AmazonSSMManagedInstanceCore` (3) |
| Instance role (`ssm.sessionLogging`) | Write to the declared log group or bucket, use of its key                                                                         | The declared destination | Session logging (G4)                                       |
| Instance role (`patching`)           | Patch Manager scan actions and AWS-owned S3 buckets; Run Command for `inPlace`                                                    | See Research summary     | Patching (2, 2a); exact list to test                       |
| Instance role (`scaling.drain`)      | `autoscaling:CompleteLifecycleAction`                                                                                             | Its own group            | Ending a drain early (G7)                                  |
| Instance role (`permissions`)        | As declared; wildcards need a `justification`                                                                                     | As declared              | Services Anvil doesn't wrap (4)                            |
| Backup role (`storage.backup`)       | `ec2:CreateSnapshot`                                                                                                              | This instance's volumes and new snapshots | Taking the backup (G6)                    |
| Backup role                          | `ec2:CreateTags`                                                                                                                  | Snapshots in the region  | Backup tags each snapshot after creating it, so `ec2:CreateAction` can't narrow it |
| Backup role                          | `ec2:DeleteSnapshot`, `ec2:CreateVolume`                                                                                          | Snapshots tagged `aws:backup:source-resource` | Expiring and restoring Backup's own snapshots. The tag holds the backup job ID, not the volume, so it can't be narrowed to these volumes |
| Backup role                          | `ec2:CreateVolume`; `ec2:CreateTags` with `ec2:CreateAction` `CreateVolume`                                                       | New volumes              | Restoring to a new volume                                  |
| Backup role                          | `ec2:DescribeVolumes`, `DescribeSnapshots`, `DescribeTags`, `DescribeSnapshotTierStatus`                                          | `*`                      | No resource-level permissions: AWS only accepts `*`        |
| Backup role                          | `backup:TagResource`                                                                                                              | Recovery points in the account | Recovery point tags                                  |
| Backup role                          | `kms:DescribeKey`; `Decrypt`, `GenerateDataKeyWithoutPlaintext`, `ReEncryptFrom`/`To` and `CreateGrant` (for AWS resources) only through EC2 | The volumes' key; with `aws/ebs`, keys in the account (its ARN isn't known before first use) | Encrypted snapshots and restores |

## Grants

| Method | Actions | Resource |
|---|---|---|
| `instance.grantStartStop(target)` | `ec2:StartInstances`, `ec2:StopInstances` | The instance ARN |
| `instance.grantNetworkAccess(target, { ports })` | One-way security-group rules from the target, on ports the instance declares | The two security groups |

`grantStartStop` is for whatever starts and stops the instance on a schedule
or on demand, e.g. a scheduled Lambda that stops dev or standby instances
outside working hours. There is no `grantDescribe` (4). With `scaling` or a
group, `grantStartStop` fails preview.

`Ec2Instance` is also a grant target, like `Lambda`: any resource grant
(`bucket.grantRead(worker)`, `queue.grantSendMessage(worker)`) attaches to the
instance role, and it can take grants through a VPC endpoint (it has a
security group). In Go, wrap it with `anvil.Ec2InstanceTarget(name, inst)`.

## Cost

Figures from the decisions above; the instance itself costs whatever
`instanceType` the user picks (Cost 1).

| Scenario                                       | Monthly cost                                                         | Source                    |
| ---------------------------------------------- | -------------------------------------------------------------------- | ------------------------- |
| Stopped                                        | Volumes (and any Elastic IP) only                                    | Minor items, Gap analysis |
| Defaults                                       | The instance type; `aws/ebs` encryption and no public IP add nothing | 6, 7                      |
| `encryption: { createKey: true }`              | About $1 per key                                                     | 6                         |
| fck-nat Elastic IP for credential pinning      | About $3.60                                                          | 1                         |
| `detailedMonitoring: true`                     | About $2.10 per instance                                             | Cost 4                    |
| SSM through interface endpoints, no NAT        | About $7.30 per endpoint per zone                                    | DX 5                      |
| Burstable at full CPU with `unlimited` (hatch) | e.g. ~$46 extra on a busy `t4g.small`                                | Cost 2                    |
| Rollout at the default 200%                    | Up to double the boxes for ~10 minutes                               | Scaling 3                 |
| `spot.enabled`                                 | Often 60–90% less than on-demand                                     | Cost 3                    |

## Left out

Recorded in the decisions above, with the reasons:

- Domain allow-lists and per-workload SNI filtering (0).
- A `publicIp` field; public IPs only through the hatch (7).
- Detecting secrets in `userData` (5).
- `grantDescribe` and a built-in `runSchedule` (4).
- `instanceType` validation beyond the format check (DX 2).
- Vpc endpoint presets for SSM (DX 5).
- `stopProtection` field (G5) and `stateless` field ("`stateless` dropped").
- CIDR-based ingress (11).
- `import` of existing Auto Scaling groups ("AutoScalingGroup: no import").
- Service namespaces such as `anvil.aws.ec2.Instance` (Naming).
- `orgPermissionSets`, until the Org component exists (3).

---

## Testing

- **Unit tests:** one `_test.go` per feature file in `provider/aws/ec2Instance/`,
  plus `autoScalingGroup_test.go`. In PR #172 as first written: config
  resolution, secure defaults, instance family detection and grant scoping.
- **Deployed:** Zebebles deployed and tested the PR #172 version on
  2026-12-15. Before that, the original doc listed as not yet verified on AWS:

- The AL2023 parameter lookup per architecture, and `ignoreChanges` on `ami`
  across a parameter update.
- `creditSpecification` and `disableApiTermination` on update.
- An SSM session through a NAT and through VPC endpoints.
- `grantStartStop` from a scheduled Lambda.

- Still to **test** on AWS (from the research and decisions): both credential
  pinning paths and an off-box replay, and a `createKey` volume attach (1);
  a session with no `ec2messages` endpoint (DX 5); the exact `patching`
  permissions and AL2023 release behaviour (2, 2a); `/dev/sdf` on AL2023
  (9 + 10); a Spot hibernate interruption on t4g (Cost 3); a 200% rollout
  against the vCPU quota (Scaling 3).

## Open questions

- The exact shape of the credential-pinning statement, and whether to add
  AWS's second statement on `aws:ec2InstanceSourcePrivateIPv4` for endpoint
  traffic (1, Research summary).
- The release check as a `Custom:AL2023Release` compliance item, and a
  `Custom:RebootPending` item for `reboot: 'never'` (2a, G6).
- The rules table under Cost 5 / Scaling is marked "proposed, to confirm".
- How the component sees the previous architecture after creation (DX 1).
- For `orgPermissionSets` later: the tag condition on the document ARN, and
  SCP size per managed set (3).

## Follow-ups

- **Vpc: isolated subnet tier.** Today Vpc has public and private subnets
  only, and `nat` routes every private subnet through NAT, so one Vpc can't
  hold both NAT'd compute and a box with no route out. Add a third tier
  (`isolatedSubnetIds`; route table with no default route; free). Gives the
  route-table layer under item 0's security-group rules (defence in depth),
  and makes the tier visible when an instance picks its subnet (DX 3). Useful
  for Lambda and DSQL too. Separate change to the Vpc component.
- Prefix lists as a `cidrs` destination (item 0).
- Vpc DNS Firewall with AWS managed threat lists by default (item 0).
- Move ComplianceScanner and DSQL backup to the standard schedule shape (low priority).
- Align Bucket/Lambda `encryption: 'kms'` with item 6's object shape.
- Bring Lambda `permissions` up to item 4's rules (`effect`, `justification`, stable naming).
- Org: `pinInstanceCredentials` and `restrictInstanceSessions` guardrails (later).
- Load balancer component (needed in front of a scaled group for most web uses).
