# Contributor guidelines: decisions

**Status:** Agreed 2026-12-18. Written up in `CONTRIBUTING.md`, `AGENTS.md`,
`contributing/` and `.github/pull_request_template.md`. Decisions are recorded here as they're agreed, with
the reasoning, so the contributor guide, `AGENTS.md` and the PR template can
quote them.

**Background:** outside contributions arrived before there was a process for
them. PR #172 (Ec2Instance) was a good start, but the maintainer had to
rebuild every design question afterwards, pillar by pillar
(`contributing/design/ec2-instance/design.md`). The goal is that a contributor
answers all of those questions _before_ review, and the record stays in the
repo.

Most contributors will use an AI agent, and that's expected non AI PR's are welcome as well, but slop is not. AI use is fine but it needs to be thought out. The guidelines
are written so that the agent runs the design review with the contributor.

**How the main agent runs the interview:** it condenses the research, then
asks one question at a time. Each option comes with examples and its pros
and cons, and it recommends one.

**Question bank:** `question-bank.md` in the contributing folder, grouped by
pillar so each research brief maps to one section.

---

## 1. Where the guidelines live

### Decision

- A top-level **`contributing/` folder** holds the guide, the design-review
  process and the templates. They don't go in `docs/` (that's for users).
- An **`AGENTS.md`** at the repo root is the entry point for the contributor's
  AI agent.
- `CONTRIBUTING.md` stays at the root (GitHub links to it) and points into
  `contributing/`.

### Why

Contributor material is a different audience from user docs, and it's easier
to find and keep up to date when it all sits together. Agents look for
`AGENTS.md` at the root.

---

## 2. How a contributor works out the design: an agent-led review

### Decision

A contributor doesn't open a PR saying "I want to make this component". They
**work through the design with their agent, justifying decisions**, the
same way the Ec2Instance review was done and how all components are created.

1. The contributor names the component (e.g. an Application Load Balancer).
2. The agent sets out the structure: the provider (AWS), the folder, the main
   file, `schema.json` and one file per feature (see 3).
3. The agent **looks up current AWS best practice and documentation** for the
   service and links its sources.
4. They go through the pillars one decision at a time: security and least
   privilege first, then dev experience, cost, scaling, and how it hooks into
   grants. For each decision the agent gives options, concrete scenarios and a
   recommendation, and the contributor decides and **justifies** the choice.
5. Every decision, with its reasoning and trade-offs, is recorded in a
   **design decisions doc** that ships with the PR.
6. If user is unsure of something it needs to be addressed in open questions in the PR template at the bottom

**Design first, then code.** The design (proposal and decisions) is agreed
before the code is written. Both go in the same PR.

**Research can fan out to subagents.** Each pillar in the guide has its own
research brief (AWS service and best practice, security and IAM, cost,
scaling, existing Anvil patterns). An agent that supports subagents can run
the briefs in parallel; one that doesn't runs them in order. Each brief
returns findings with sources. **Decisions are never delegated:** the main
agent brings the findings together and goes through decisions one at a time
with the contributor.

### Why

That's the process that caught the PR #172 issues: an AWS managed policy where
a minimal one was needed, `DescribeInstances` on `*`, `publicIp` silently
opening egress, patching against the AL2023 release lock, and DLM failing
EC2.28. An agent can run the same review up front, so the maintainer reviews
decisions that were already reasoned through instead of finding the questions.

---

## 3. Component layout

### Decision

```
provider/<cloud>/<component>/
  <component>.go        main file: args, outputs, constructor; wires the features together
  schema.json           hand-written inputs and outputs (x-upstream-* fields)
  <feature>.go          one file per feature (network.go, encryption.go, storage.go …)
  <feature>_test.go     a test file per feature
  grants.go             grant methods, if the component can be granted access
```

`provider/aws/ec2Instance/` is the reference example. The main file stays
short and only wires the features together.

### Why

Nobody should have to edit a 10,000-line file. Each feature can be read,
reviewed and tested on its own, which keeps the codebase clean.

---

## 4. Security baseline

### Decision

- Secure by default and least privilege. Users opt out explicitly.
- Roles start **empty**. Access is added only through grants, never through
  broad default or managed policies.
- Components that build and link multiople resources together can be least privlieged wiring but only what it needs and never over grants

---

## 5. Which changes need a design review

### Decision

- Every new component, and any change that needs one, comes with a design
  review. PRs without one aren't accepted.
- Small PRs (docs, obvious bug fixes, small options) are decided case by
  case and usually don't need one.
- A change the component needs in another component: a **breaking** change
  goes in its own PR first. Enhancements can go in the same PR.

---

## 6. PR template

### Decision

Every component PR includes:

1. **An API overview:** a minimal example, and a full example that uses every
   option.
2. **The design decisions doc**, justifying each decision and its trade-offs
   (see 2).
3. **How it was tested:** unit tests, and what was deployed and checked.

---

---

## 7. Testing

### Decision

- A real deploy to AWS is required. How it's proved is still to be decided;
  for now, an explanation of what was deployed and checked is enough.

---

## 8. Code comments feed the docs site

### Decision

Contributors don't write the anvil-fe docs page. Schema descriptions and code
comments are used for the frontend docs, so they're **brief and to the
point**: what a field does and its default, not long explanations of why it
was built for one use case. The reasoning goes in the design decisions doc.

---

## 9. Quality bar ("no slop")

### Decision

Thought-out AI use is welcome, and so are non-AI PRs. Slop is not: messy
code, no thought put in, no design decisions, or not following the folder
structure. The maintainer closes PRs that don't fit, at their discretion.

---

## 10. SDK side of a component

### Decision

- Contributors edit only `provider/<cloud>/<component>/` and the grants config
  (`scripts/grants/configs/<component>-config.ts`).
- Everything under `sdk/` is generated by `go run ./build build` and committed
  with the change. It's never edited by hand.
- An overlay (`sdk/overlays/<lang>/`) is used only when the schema can't
  express something. It's justified in the design doc and agreed with the
  maintainer first, because overlays are where the three SDKs drift apart.
- Before the PR: `go run ./build build` and `go test ./...` pass.

---

## 11. Security Hub control mapping: not required (for now)

### Decision

Not part of the guidelines yet. Contributors may include one if it's useful.

### Why

Not every account has Security Hub turned on, and it costs money after a
30-day trial (charged per check, per account, per region).

---

## 12. Folder structure

### Decision

```
AGENTS.md                         entry point for the contributor's agent; points into contributing/
CONTRIBUTING.md                   short; points into contributing/
contributing/
  README.md                       the guide (layout, build, PR process)
  design-review.md                how the agent runs the review, research briefs per pillar
  question-bank.md                questions per pillar
  templates/                      design decisions doc template
  design/<component>/             design docs, one folder per component
  design/<feature>/               cross-cutting designs (site protection, forward references, org …)
docs/
  component/                      general technical docs for components
  blog/                           stays for now; will move out eventually
.github/pull_request_template.md
```

- Design docs that cover several components get a folder named after the
  feature. Overlap with component folders is fine; the point is that it's
  documented.
- Existing `docs/design/` files move into `contributing/design/`, which
  includes this file. Done 2026-12-18; `docs/design/` no longer exists.
- Each folder holds `design.md`; `org/` keeps its own files.
- `adding-a-site-framework.md` is a contributor checklist, so it sits in
  `contributing/`.
- Runtime docs go under the component in `docs/component/`, e.g.
  `docs/component/lambda/runtime-rust.md`.
- The language guides move to `docs/sdk/<lang>/` (`go`, `nodejs`, `python`);
  the build copies each into its SDK's README.
- `llm-server` is treated like any other design: `contributing/design/llm-server/`.

### Packaging (closes the open question)

B: a short `AGENTS.md` pointing into `contributing/`, with per-pillar
research briefs that an agent may hand to subagents (decision 2). Works with
any agent and reads fine for people.

---

## Open questions

None. The language guides and the `docs/design/` move are settled under
decision 12.
