# AGENTS.md

Instructions for AI agents working in the Anvil repo, usually helping an
outside contributor.

Anvil is a Pulumi component provider with secure defaults for AWS and GCP.
Components are written in Go (`provider/<cloud>/<component>/`) and generate
TypeScript, Python and Go SDKs.

## Before writing any code

1. Read [`contributing/README.md`](contributing/README.md): the process, the
   component layout and the house rules.
2. If the change needs a design review (a new component, or a change to IAM,
   networking, encryption or anything account-level), run
   [`contributing/design-review.md`](contributing/design-review.md) with the
   contributor first. **Design first, then code.**

## How to run the design review

- Research each pillar's brief; use subagents in parallel if you can. Every
  AWS claim needs a link to AWS docs.
- Condense the findings, then ask the contributor **one question at a time**,
  each with options, example code, pros and cons, and a recommendation.
- **The contributor decides and justifies.** Never make a design decision for
  them. If they're unsure, record it under Open questions.
- Record each decision and its Why in
  `contributing/design/<component>/design.md`
  (template: [`contributing/templates/design.md`](contributing/templates/design.md)).

## Rules

- Follow the layout: a short main file, one file per feature, a test file per
  feature. [`provider/aws/ec2Instance/`](provider/aws/ec2Instance/) is the
  reference.
- Roles start empty; access comes from grants. No AWS managed policies, and
  no `*` without a reason in the design doc.
- Never change account-wide settings from a component: warn at preview.
- Cost and behaviour changes are opt-in. Replacements are never silent.
- **Never hand-edit generated files:** anything under `sdk/` (outside
  `sdk/overlays/`), `provider/cmd/anvil/main.go`, `*.grants.ts`,
  `*_grants.py`. Change the source and run `go run ./build build`.
- Keep schema descriptions and comments brief; they become the docs site.
- Before the PR: `go run ./build build` and `go test ./...` pass.

## Testing

Follow [`contributing/testing.md`](contributing/testing.md):

- Write a test plan from the design doc and show it to the contributor.
  Every security decision gets a negative test (it's denied, or it can't be
  reached).
- Deploy a small phased test app to the contributor's own account and stage.
  Include probes, refused changes at preview, grants, and destroy.
- Record real output only. When something fails, record it, fix it, re-run
  it, and mark it as fixed.
- Write the report at `contributing/design/<component>/testing.md`
  (template: [`contributing/templates/test-report.md`](contributing/templates/test-report.md)),
  including the bugs found and fixed and what wasn't tested.

## Opening the PR

Fill in [`.github/pull_request_template.md`](.github/pull_request_template.md).
