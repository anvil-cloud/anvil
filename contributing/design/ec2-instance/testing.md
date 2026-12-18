# Ec2Instance and AutoScalingGroup — test report

Design: [`design.md`](design.md). How to test:
[`contributing/testing.md`](../../testing.md).

**Date:** 2026-12-18
**Branch / commit:** `feat/ec2-instance-review` @ 25f10b08 plus the
uncommitted fixes in section 4
**Region:** ap-southeast-2 (dev account, stage `damienpace`)
**Test app:** `~/Desktop/testForwardRef` (TypeScript), phases 0–5

Everything below was run against real AWS unless marked otherwise.

Legend: ✅ pass · ❌ failed (bug) · 🔧 failed, fixed, re-verified on AWS ·
⚠️ fixed, unit tests only · ⏭ not run

---

## 1. Scope

Tested: what Anvil deploys and configures. That covers:

- the instance and its security defaults;
- credential pinning and Session Manager;
- the network grant;
- storage: the data volume, created key and backups;
- patching (`scan` and `inPlace`);
- the AutoScalingGroup component;
- preview errors and warnings;
- replacements;
- destroy.

Not tested: AWS's own behaviour once configured (scaling under load, an
instance refresh running to completion, scheduled jobs firing). That's AWS's
job, and performance is the user's. See section 6.

Each phase built on the previous one; later phases kept earlier resources
(the probe Lambda, data volume, key) rather than tearing them down.

| Phase | Adds |
|---|---|
| 0a–0d | Preview-only refusals |
| 1 | Vpc (fck-nat), Bucket, Ec2Instance `worker` (t4g.micro, `ssm`, `ports [8080]`, `grantRead`) |
| 2 | Probe Lambda in the VPC, `worker.grantNetworkAccess(probe, { ports: [8080] })`, instance listening on 8081 too |
| 3 / 3b | `storage.data` 10 GiB, hourly backup, `encryption.createKey`, mount script; 3b pins an older `ami` |
| 4 / 4b | Pin removed, `patching: scan`; 4b `inPlace` |
| 5 / 5b | AutoScalingGroup `web` (min 2, max 4, `cpuTarget 50`, `drain 60`, checkpoints 50/100), probe granted 8080 on it; 5b changes `userData` |

## 2. How it was run

| Round | What | Code |
|---|---|---|
| 1 | Phases 0–5 in order | 25f10b08 plus fixes as they landed |
| 2 | Each failed case re-run after its fix (marked 🔧) | Uncommitted working tree |

Probes: `check.sh` runs commands on the box through `ssm send-command`, and
the probe Lambda tries ports from inside the VPC. IAM negatives used real
calls (`AccessDenied`) or `iam simulate-custom-policy`. In this account
`simulate-principal-policy` reports `explicitDeny` for everything, because of
the Org's SCPs, so it was only used for comparison.

## 3. Results

### Phase 0: refused at preview

| Change | Expected | Result | Message shown |
|---|---|---|---|
| `vpc.nat` on a VPC without NAT | Fails | ✅ | needs `hasNat` |
| `storage.data` with `scaling` | Fails | ✅ | storage.data can't be used with scaling |
| `permissions` wildcard without `justification` | Fails | ✅ | wildcard needs a justification |
| `httpTokens: optional` without `imdsV1` | Fails | ✅ | needs imdsV1 |

### Phase 1: baseline and security

| Case | Expected | Result | Evidence |
|---|---|---|---|
| Fresh deploy | Deploys | ✅ | 1m 14s; warns EBS default encryption is off (EC2.7), changes nothing account-wide |
| SSM registration | Online | ✅ | `describe-instance-information`: Online |
| IMDSv1 | Refused | ✅ | 401 |
| `grantRead` on the bucket | Read works, write denied | ✅ | `s3 cp` ok; `PutObject` AccessDenied |
| Ungranted call | Denied | ✅ | `ec2:DescribeInstances` AccessDenied |
| Copied role credentials used off the box | Denied | ✅ | `s3api get-object`: explicit deny in an identity-based policy (pinning) |
| Security group | No inbound; 443 out only | ✅ | rules list |
| Root volume | gp3, encrypted, 8 GiB | ✅ | `describe-volumes` |
| Instance | Hop limit 1, IMDS required, no key pair, no public IP | ✅ | `describe-instances` |
| SSH | Unreachable, no keys | ✅ | `authorized_keys` empty; no public IP, no inbound rule, no key pair (sshd listens; see section 5) |
| Who can start a session | Admins only | ✅ | Only AdministratorAccess roles hold `ssm:StartSession`/`SendCommand` |

### Phase 2: network grant

| Case | Expected | Result | Evidence |
|---|---|---|---|
| Probe to 8080 (granted) | Reached | ✅ | HTTP 200 |
| Probe to 8081 (listening, not granted) | Unreachable | ✅ | timeout |
| Worker security group | 8080 in from the probe's group only | ✅ | one inbound rule, referencing the probe's group |
| Probe security group | 8080 out to the worker's group only | ✅ | one egress rule, no internet |
| Probe Lambda first deploy | Active | 🔧 | Bug 1 |

### Phase 3: storage, key and backups

| Case | Expected | Result | Evidence |
|---|---|---|---|
| Adding `createKey` | Preview says the instance is replaced | 🔧 | Bug 2 |
| Created key | Customer managed, rotation on, account-only policy | ✅ | `describe-key`, rotation true, one `AccountAdmin` statement |
| Root and data volumes | gp3, encrypted with the new key | ✅ | `describe-volumes` |
| Data volume mounted | `/data` writable | ✅ | wrote `/data/hello` |
| Re-preview after deploy | No key warning | ✅ | "No changes" |
| Security and network checks on the new box | Pass | ✅ | box 4/4, pinning, probe 8080/8081 |
| 3b: pin an older `ami` | Preview says replaced | 🔧 | Bug 3 |
| 3b: replacement with a data volume | Data survives on the new box | 🔧 | Bug 4; after the fix `/data/hello` kept its earlier timestamp, volume not reformatted |
| Backup plan | Hourly, 1-day retention, selects only the data volume | ✅ | `get-backup-plan`, `get-backup-selection` |
| Backup role | Scoped, no managed policies | 🔧 | Bug 5 |
| On-demand backup with the scoped role | Completes | ✅ | job COMPLETED; snapshot encrypted with the instance's key |
| Restore to a new volume with the scoped role | Completes | ✅ | restore COMPLETED (test volume then deleted) |
| Backup role negatives | Denied | ✅ | simulate-custom-policy: snapshot of another volume, RunInstances, PassRole, DeleteVolume, ModifySnapshotAttribute, ssm:GetParameter, a non-Backup snapshot delete, the key outside EC2, another key through EC2 all denied |

### Phase 4: patching

| Case | Expected | Result | Evidence |
|---|---|---|---|
| Removing the 3b `ami` pin | No replacement | ✅ | preview and deploy add only the 5 patching resources; same instance ID |
| Maintenance window | Hourly UTC, targets this instance only | ✅ | `get-maintenance-window`, targets |
| Instance role patching policy | Scoped, no managed policy | ✅ | 3 `ssm:` on `*` (no resource-level), documents on `AWS-RunPatchBaseline`, S3 on Patch Manager buckets |
| `scan` run | Succeeds, reports compliance | ✅ | 0 missing, 0 failed; COMPLIANT in SSM; works without `ec2messages` |
| 4b: `scan` → `inPlace` | Only the document changes | ✅ | preview: Document update |
| `inPlace` run | Upgrade, scan, release check | ✅ | `dnf`: nothing to do; COMPLIANT |
| Reboot path (marker created by hand) | Reboots, document resumes | ✅ | rebooted 05:10:36; scan and release check ran after; `/data` remounted; agent active |

### Phase 5: AutoScalingGroup

| Case | Expected | Result | Evidence |
|---|---|---|---|
| Deploy | 2 boxes InService | ✅ | `describe-auto-scaling-groups` |
| Launch template | IMDSv2, hop 1, encrypted gp3, standard credits, no key, no public IP | ✅ | `describe-launch-template-versions` |
| Drain hook | 60 s on terminating, then continue | ✅ | `describe-lifecycle-hooks` |
| Scaling policy | Target tracking 50% CPU | ✅ | `describe-policies` |
| Single-zone warning | Warns when every subnet is in one zone | 🔧 | Bug 6 |
| Box security, pinning, `grantRead` | Same as phase 1 | ✅ | box 4/4, pinning PASS |
| Probe's grant to the group | 8080 reached, 8081 not | ✅ | probe; one inbound rule |
| `userData` | Applied | ✅ | `/etc/anvil-test` = rollout-1 |
| 5b: change `userData` | In-place update starts a refresh with the design's settings | ✅ | checkpoints [50, 100], delay 120, min 100 / max 200 healthy, auto-rollback |

### Destroy

| Case | Expected | Result | Evidence |
|---|---|---|---|
| Destroy with backups in the vault | Completes | 🔧 | Bug 8. Before the fix: `Backup vault cannot be deleted because it contains recovery points`, and the stack was left half destroyed |
| Failure message | Gives a command that works | 🔧 | Bug 9 |
| `--delete-backups` | Deletes the backups, then everything | ✅ | `Deleted 2 backup(s)`; `Destroy complete — 5 deleted in 40s` |
| Vault already deleted by Pulumi | No warning | 🔧 | Bug 10 |
| Data volume `onDestroy: snapshot` | Final snapshot kept | ✅ | `snap-03d16c4d0087087c2` |
| Created key | Scheduled for deletion, 30 days | ✅ | `PendingDeletion`, 2027-01-17 |
| Leftovers | None | ✅ | No instances, volumes, ENIs, VPC, roles, group, launch template, maintenance window, documents, vault, plan, bucket or log group |
| Answer "no" (keep backups) | Vault and backups kept, destroy completes | ⚠️ | Unit tests only: the test stack's vault predates `RetainOnDelete`, so only the yes path could finish it |

## 4. Bugs found and fixed

| # | Bug | Fix | Re-verified on AWS |
|---|---|---|---|
| 1 | A VPC Lambda's first deploy left it `Failed` (`InsufficientRolePermissions`): IAM hadn't propagated, and `DependsOn` doesn't wait for it. A second deploy reported success while it stayed Failed. | `lambda/iamwait.go`: a VPC Lambda whose role is under 2 minutes old waits 15 s before creation. Later deploys and non-VPC Lambdas don't wait. Misleading comment fixed. | ✅ fresh role and function Active first time, 19 s apart; redeploy 23 s |
| 2 | Changing the disk key replaced the instance without a preview warning (design: "preview must say so plainly"). | `ec2Instance/keychange.go`: compares the root volume's key with the wanted key (`aws/ebs`, the created key's alias, or `kmsKeyArn`) and warns REPLACED, root contents lost (and data volume re-created if one exists). | ✅ warning shown; none after deploy |
| 3 | Changing a pinned `ami` replaced the instance without a warning. | `image.go`: `warnPinnedImageChange`. | ✅ |
| 4 | Replacing an instance with `storage.data` failed: the new attachment was created before the old one was removed (`VolumeInUse`). | `storage.go`: attachment uses `DeleteBeforeReplace`. Order: new box, stop old box, detach, attach, delete old box. | ✅ data kept |
| 5 | The backup role used `AWSBackupServiceRolePolicyForBackup` and `...ForRestores` (294 actions, 20 services, incl. `ec2:RunInstances` on `*`, `iam:PassRole` to EC2 for any role, `ec2:DeleteSnapshot` on every snapshot). | `backup.go`: one scoped inline policy (design.md, Permissions) and `aws:SourceAccount` on the trust policy. | ✅ backup and restore complete; negatives denied |
| 6 | The one-zone warning only ran when `subnets` was set, never for the VPC's default subnets. | `autoScalingGroup.go`: check the subnets the group uses. | ✅ warning shown; no change to the group |
| 8 | Destroy failed once the vault held any backup (AWS won't delete a vault with recovery points), leaving the stack half destroyed. | Vault is `RetainOnDelete`. `anvil destroy` lists the backups and asks "Delete backups as well?" (default no; `--delete-backups` for scripts; no terminal means no). Yes deletes them before the destroy; empty vaults are removed after. (`cmd/anvil/cmd/destroy_backups.go`) | ✅ yes path; ⚠️ no path unit tests only |
| 9 | The destroy failure hint said `anvil destroy --yes`, a flag that doesn't exist. | `ui.go`: `anvil destroy --stage <stage>`. | ✅ |
| 10 | After Pulumi removed an empty vault, the CLI warned "Could not delete vault … AccessDenied": AWS Backup answers AccessDenied, not NotFound, for a vault that doesn't exist. | Check `ListBackupVaults` first; a vault that's gone counts as removed. | ⚠️ unit tests and the AWS CLI showed AccessDenied for a missing name; not re-run end to end |
| 7 | `vpc.network` was undefined at runtime in the TS SDK (type-only re-export dropped), and the getter threw on a `Vpc` with no args. | `sdk/overlays/nodejs/_extras.ts` (bare import), `vpc_network.ts` (`__anvilName` check). | ✅ phase 1 deployed with `{...network.network}` |

## 5. Known issues and gaps

- **The CLI hides replacements unless you pass `--verbose`.** The summary
  says "N to change". Ec2Instance now warns for its own replacements; other
  components don't. Needs a CLI fix.
- **A key change on an existing data volume only warns.** It's re-created and
  its data lost. Whether to refuse it at preview, as a shrink is, is undecided.
- **sshd listens on 22** (the AL2023 default). It can't be reached: no
  public IP, no inbound rule, no key pair, password auth off.
- **ssm-user has passwordless sudo**, and Run Command runs as root. The
  boundary is IAM: who holds `ssm:StartSession`/`SendCommand`. Session logging
  and restricting those actions belong in the Org.
- **Removing a VPC Lambda** can hold a deploy for 20–40 minutes while AWS
  releases its network interface (Lambda's behaviour, not this component's).
- **The state bucket sees intermittent S3 connection resets** on this network.
  Each needed a manual retry; Anvil doesn't retry them.
- **DSQL's backup role** still uses `AWSBackupServiceRolePolicyForBackup`:
  [#173](https://github.com/anvil-cloud/anvil/issues/173).

## 6. Not tested

| What | Why |
|---|---|
| Scaling under CPU load; an instance refresh running to completion | AWS behaviour; Anvil's part (policy, refresh preferences) was checked |
| A scheduled backup firing | AWS behaviour. One did run (05:00 UTC); an on-demand job tested the role |
| `inPlace` installing real updates | The image was already on the latest release |
| `ssm.sessionLogging` | Not in the test app |
| Spot, hibernation, `schedule` start/stop, `grantStartStop` | Not in the test app; unit tests only |
| Python and Go SDKs | TypeScript only. The SDKs have no tests of their own (bug 7 went uncaught) |
| Reachability Analyzer | Covered by the security group rules and the probe |
| `kmsKeyArn` (bring your own key), `patching: replace` | Not in the test app; unit tests only |

## 7. Unit tests

| File | Covers |
|---|---|
| `ec2Instance/keychange_test.go` | When a key change counts as a replacement; telling a missing alias from an unreadable one |
| `ec2Instance/image_test.go` | Architecture per family; pinned `ami` changes |
| `ec2Instance/backup_test.go` | Backup role: only EBS, KMS and its recovery points; snapshots only of its volumes; key only through EC2; trust pinned to the account |
| `lambda/iamwait_test.go` | Wait only for a role created this deploy |
| `cmd/anvil/cmd/destroy_backups_test.go` | Finding the stack's vaults; only an explicit yes deletes backups; the kept-backups message |
| other `ec2Instance/*_test.go`, `autoScalingGroup_test.go` | Each feature's policies, defaults and preview errors |

## 8. Cleanup

Everything destroyed: yes, except what's kept on purpose:

- `snap-03d16c4d0087087c2`, the data volume's final snapshot (`onDestroy: snapshot`)
- the created KMS key, pending deletion until 2027-01-17
- the project's state bucket (`anvil init`)
