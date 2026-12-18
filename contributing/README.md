# Contributing to Anvil

This is the full guide. [`CONTRIBUTING.md`](../CONTRIBUTING.md) is the short
version, and [`AGENTS.md`](../AGENTS.md) is the entry point for your AI agent.

Anvil is secure by default, not by accident. Every component makes the same
promises: least privilege, nothing account-wide changed behind your back, no
surprise costs, no silent replacements. Contributions are judged on whether
they keep those promises, so most of this guide is about how to show that
yours does.

## How a contribution works

**Design first, then code.**

1. **Design.** Work through the design with your agent (or on your own) using
   [`design-review.md`](design-review.md). Research the AWS service, then decide
   each question one at a time, with options, examples, and pros and cons.
   Record every decision and why in a design doc, from
   [`templates/design.md`](templates/design.md), saved at
   `contributing/design/<component>/design.md`.
2. **Code.** Build what the design says, in the [layout](#component-layout)
   below.
3. **Test.** Deploy it to a real AWS account and test it, security cases
   included, following [`testing.md`](testing.md). Write up what passed, what
   broke and what you fixed in `contributing/design/<component>/testing.md`.
4. **PR.** Open one PR with the design doc and the code. The
   [PR template](../.github/pull_request_template.md) asks for the API, the
   design doc, how you tested it, and your open questions.

Anything you're unsure about goes under **Open questions** in the design doc
and the PR. That's expected; guessing isn't.

### Which changes need a design review

| Change | Design review |
|---|---|
| New component | Yes |
| A change to IAM, network access, encryption, or anything account-level | Yes |
| A new option that changes behaviour or adds cost | Usually; ask in an issue if unsure |
| Docs, typos, obvious bug fixes | No |

PRs that need a design review and arrive without one aren't accepted. Small
PRs are decided case by case.

**Changes to other components.** If your component needs another component
to change (say, a new Vpc output): a **breaking** change goes in its own PR
first. Enhancements can go in the same PR, listed in the design doc.

### AI is welcome, slop is not

Use an AI agent if you like; most people will, and the process is written for
it. PRs written without AI are just as welcome. What isn't welcome is slop:
messy code, no thought put in, no design decisions, or not following the
folder structure. Those PRs are closed at the maintainer's discretion.

## Setup

**Prerequisites:** Go 1.26.6+, Node.js 18+, Python 3.9+, the Pulumi CLI, and
an AWS account to deploy what you build.

```sh
git clone https://github.com/anvil-cloud/anvil.git
cd anvil
go run ./build build
export PATH="$PATH:$(pwd)/bin"
```

| Command | What it does |
|---|---|
| `go run ./build build` | Full pipeline: generate, merge, registry, compile, SDKs |
| `go run ./build binary` | CLI binary only (fast, for CLI-only changes) |
| `go run ./build build-provider` | Compile the provider binary |
| `go run ./build install` | Build and install `anvil` and the provider to `/usr/local/bin` |
| `go run ./build clean` | Remove build artifacts |

How the pipeline works: [`scripts/README.md`](../scripts/README.md).

## Repo layout

| Path | What lives there |
|---|---|
| `cmd/anvil/` | The `anvil` CLI |
| `provider/<cloud>/<component>/` | One component each |
| `provider/internal/` | Code shared between components |
| `scripts/` | Code generation, schema merge, registry, grants, SDK scripts |
| `sdk/` | Generated SDKs, plus hand-written overlays in `sdk/overlays/` |
| `contributing/` | This guide, the design review, and design docs |
| `docs/component/` | General technical docs for components |

## Component layout

```
provider/<cloud>/<component>/
  <component>.go        main file: args, outputs, constructor; wires the features together
  schema.json           hand-written inputs and outputs
  <feature>.go          one file per feature (network.go, encryption.go, storage.go …)
  <feature>_test.go     a test file per feature
  grants.go             Go grant methods, if the component can be granted access
```

[`provider/aws/ec2Instance/`](../provider/aws/ec2Instance/) is the reference.
The main file stays short: it reads the args, calls each feature, and sets the
outputs. Nobody should have to edit a 10,000-line file. Start the main file
with a package comment that says what the component guarantees and the order
it builds things in (see `ec2Instance.go`).

- **Constructor:** `New<Pascal>(ctx, name, args, opts)` returning
  `(*T, error)`. The build finds it and registers it; `provider/cmd/anvil/main.go`
  is generated, so don't edit it.
- **`schema.json`:** declares `x-upstream-provider`, `x-upstream-token` and
  `x-upstream-version`, so the build can add typed `hatch` overrides. See
  [`scripts/generate/README.md`](../scripts/generate/README.md).
- **Folder name:** camelCase (`ec2Instance`, `autoScalingGroup`). The design
  doc folder is kebab-case (`contributing/design/ec2-instance/`).

Adding a **site framework** (Astro, Nuxt, Next.js …)? Also follow
[`contributing/adding-a-site-framework.md`](adding-a-site-framework.md).
It covers two traps that only show up after a real deploy.

### Grants

If other resources can be granted access to your component, or it can
receive grants, add a config in `scripts/grants/configs/` and register it in
`configs/index.ts`. The TypeScript and Python grant methods are generated from
it. See [`scripts/grants/README.md`](../scripts/grants/README.md).

### The SDKs

- Only edit `provider/<cloud>/<component>/` and your grants config.
- Everything under `sdk/` is generated by `go run ./build build`. Commit the
  generated changes with your PR, and never edit them by hand.
- An overlay (`sdk/overlays/<lang>/`) is only for something the schema can't
  express. Justify it in the design doc and agree it with the maintainer
  first: overlays are where the three SDKs drift apart.

## House rules

These come from past reviews. The design review asks about each one.

**Security**
- Secure by default, least privilege. Users opt out explicitly.
- Roles start **empty**. Access comes from grants, not from default or AWS
  managed policies. Permissions a component needs to wire its own resources
  together are fine if they're scoped to those resources.
- A wildcard (`*`) needs a reason: AWS only allows that action on `*`, and it
  grants nothing on its own. A grant on X only gives access to X.
- Nothing opens by side effect. Each setting does one thing, and access is
  only ever opened by a setting that says so.
- A `permissions` escape hatch takes `{ actions, resource, effect?,
  justification? }`, and a wildcard Allow needs a `justification`.
- Turning a security default off through the `hatch` warns at preview, or
  needs a justification.

**Behaviour and cost**
- **Apps never change account-wide settings.** Several projects can share an
  account, and a destroy must not turn a setting off for everyone. Read the
  setting at preview and warn, naming the fix. Enforcement belongs to the
  Anvil Org.
- Anything that adds cost or changes behaviour is **opt-in**, with the cost
  in its description.
- **Replacements are explicit.** If a change would replace a resource or lose
  data, preview fails or warns with what to do. Anvil never replaces on its
  own.
- **The user's choices stay the user's.** Don't pick sizes, tiers or other
  choices that are theirs to make, and don't validate them. Document the
  responsibility instead.

**API shape**
- Inputs are plain values and ARNs, never another component.
- Field names match other components, so a shared object can be spread into
  both.
- Every schedule is `schedule: { cron, timezone }`.
- Adopting an existing resource uses an `import` field.
- Mistakes fail at preview, with a message that says how to fix them.
- Explicit boilerplate over presets and magic.
- No loops or `map` creating resources in examples or configs.

## Comments and descriptions

Schema descriptions and code comments are used for the docs site, so keep
them **brief and to the point**: what a field does and its default. The
reasoning belongs in the design doc, not in a long comment about one use
case. You don't need to write the docs site page.

## Testing

- A test file per feature. Run from the repo root:

  ```sh
  go run ./build build
  go test ./...
  ```

- **Deploy it for real and test it.** Follow [`testing.md`](testing.md):
  a test plan from the design doc, a small phased test app, security cases
  that prove what the component *can't* do, refused changes at preview, and
  grants. Record the results in a test report
  (`contributing/design/<component>/testing.md`, from
  [`templates/test-report.md`](templates/test-report.md)), including the bugs
  you found and fixed along the way.

## Security issues

Report vulnerabilities privately through
[GitHub security advisories](https://github.com/anvil-cloud/anvil/security/advisories/new),
not in an issue or PR.

## License

By contributing, you agree that your contributions are licensed under the
[Apache-2.0 License](../LICENSE).
