# <Component> — `anvil:<cloud>:<Component>`

**Status:** Proposal | In review | Implemented
**Author:** <name> · **PR:** <link>
**Component folder:** `provider/<cloud>/<component>/`

Copy this file to `contributing/design/<component>/design.md`. How to fill it
in: `contributing/design-review.md`. Questions to answer:
`contributing/question-bank.md`.

---

## Proposal

**What it is:** one or two sentences, and who it's for.

**Minimal example**

```ts
// the least a user writes to get a working, secure component
```

**Full example**

```ts
// every option
```

**What Anvil creates**

| AWS resource | Why |
|---|---|
| | |

**Files**

| File | Feature |
|---|---|
| `<component>.go` | Main file: args, outputs, wiring |
| `schema.json` | Inputs and outputs |
| `<feature>.go` + `_test.go` | |

---

## Research summary

Short findings per brief, each with source links.

- **AWS service:**
- **Security:**
- **Cost:**
- **Scaling:**
- **Anvil patterns:**

---

## Decisions

One section per decision, in pillar order. Copy this block for each.

### 1. <The question>

**Decision:** what was chosen, with the user-facing code.

**Options considered**

- **A. <name>** — example, pros, cons
- **B. <name>** — example, pros, cons

**Why:** the reasoning, the trade-off accepted, and sources.

---

## Permissions

Every IAM statement the component creates, outside grants.

| Role | Actions | Resource | Why it's needed |
|---|---|---|---|
| | | | |

## Grants

| Method | Actions | Resource |
|---|---|---|
| | | |

## Cost

| Scenario | Monthly cost | Source |
|---|---|---|
| Idle | | |
| Defaults | | |
| Worst case | | |

## Left out

What the AWS service offers that this design doesn't, and why.

---

## Testing

The test plan: the cases you'll run, grouped into phases (see
`contributing/testing.md`). The results go in `testing.md` next to this
file.

## Open questions

Everything you weren't sure about. The maintainer answers these in review.

-
