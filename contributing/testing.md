# Testing a component

Unit tests show the code does what you meant. They don't show that it
deploys, or that it's as locked down as the design doc says. Every component
is deployed to a real AWS account and tested there, and the results go in a
test report that ships with the PR.

The report is `contributing/design/<component>/testing.md`, from
[`templates/test-report.md`](templates/test-report.md).

## 1. Unit tests

- One `_test.go` per feature file.
- Test the decisions, not just the happy path: each policy document the
  component builds (the actions and resources), each default, and each
  preview error or warning.
- `go run ./build build` and `go test ./...` pass.

## 2. Write a test plan

Before deploying, list the cases from the design doc. Every security decision
should have at least one case that would fail if the decision weren't built.
Group them into **phases**: each phase is one version of a small test app, and
each is a deploy.

Cover these kinds of case:

| Kind | What it proves | Examples |
|---|---|---|
| **Baseline** | It deploys with the minimal example and works | Fresh deploy; a redeploy with no changes shows no diff |
| **Security: what it can't do** | The defaults are as locked down as the design says | Its role is denied everything it wasn't granted; nothing can reach it without a grant; it can reach only what it declares; encryption is on with the right key |
| **Grants** | Each grant gives exactly what it says, and nothing more | The granted action works; a neighbouring action is denied; a network grant opens only its ports |
| **Refused changes** | Mistakes fail at preview, with a fix in the message | A change that would replace the resource or lose data; an invalid combination of options |
| **Warnings** | Turning a default off warns, and does what it says | Turning a security default off through the `hatch` |
| **Changes** | Updating each option in place works, and replacements happen only when asked | Change each option one deploy at a time |
| **Account-level** | Account settings are read and warned about, never changed | Preview warns when a setting is off; nothing changes in the account |
| **Destroy** | Destroy removes what it should and keeps what it should | Retained or snapshotted data is still there afterwards |

Prove security with a **negative** test: show the thing being denied or
unreachable, not just that the allowed path works.

## 3. Build a test app

Keep it outside the repo (for example `~/anvil-test-apps/<component>/`):

```
<component>/
  anvil.config.ts        the current phase (copied from phases/)
  phases/
    1-baseline.ts        minimal example
    2-grants.ts          adds a grant and a probe
    3-changes.ts         …
  check.sh               the checks, one command per check, printing pass or fail
```

- **Probes.** To test from where an attacker or a neighbour would be, deploy a
  small extra resource: a Lambda in the same VPC that tries to connect to each
  port, or one that calls the AWS API with the role it was granted. Expect it
  to succeed only on what was granted.
- **One change per deploy**, so a failure points at one thing.
- Use your own stage (`anvil deploy --stage <you>`), and destroy everything at
  the end.

## 4. Useful checks

Use AWS's own tools as evidence where you can, and paste the output.

| To show | Use |
|---|---|
| What a role is allowed | `aws iam simulate-principal-policy` for the allowed and denied actions; or call the API with the role's credentials and expect `AccessDenied` |
| What can reach a resource over the network | VPC Reachability Analyzer (about $0.10 an analysis); a probe that tries each port |
| What a resource can reach | From inside it (a session or a probe): the allowed destination works, others time out |
| The rules that were created | `aws ec2 describe-security-group-rules`, `aws iam get-role-policy`, key and bucket policies |
| Encryption and settings | `describe-*` / `get-*` calls on the resource |
| Who did what | CloudTrail `lookup-events` |
| Preview behaviour | `anvil preview` output, including the exact error or warning |

Never test against someone else's resources or account, and don't run
anything that floods a service.

## 5. Write the report

The report is a record of what happened, including what went wrong. A report
with bugs that were found and fixed is worth more than one that says
everything passed.

- **Scope and setup:** what was tested, the branch and commit, the region,
  and the test app.
- **How it was run:** the phases and rounds. If you fixed bugs and re-ran,
  each re-run is a round.
- **Results by case:** a table per phase with the case, what was expected,
  what happened, and the evidence (a command and its output, or a link to
  it).
- **Bugs found and fixed:** each bug, the fix, and whether the fix was
  re-verified on AWS or only by unit tests.
- **Known issues and gaps:** what's still wrong, and anything that's a known
  limitation rather than a bug (for example, an account setting Anvil only
  warns about).
- **Not tested:** what you didn't test, and why.
- **Cleanup:** confirm that everything was destroyed.

Use this legend in the tables: ✅ pass · ❌ failed (bug) · 🔧 failed, fixed,
re-verified on AWS · ⚠️ fixed, unit tests only · ⏭ not run.

## For AI agents

- Write the plan from the design doc first and show it to the contributor.
- Run the checks yourself where you can, and record the real output. Never
  write a result you didn't see.
- When a check fails, record it in the report before fixing it, then re-run
  it and mark it 🔧.
- Only run commands against the contributor's own test account and stage.
