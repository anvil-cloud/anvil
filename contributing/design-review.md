# Design review

How a component's design gets decided before any code is written. It's
written for an AI agent running the review with a contributor, and works
just as well for a person working through it alone.

The output is a design doc at `contributing/design/<component>/design.md`,
from [`templates/design.md`](templates/design.md). It ships in the same PR as
the code.

## The rules

1. **The contributor decides. The agent never does.** The agent researches,
   lays out options and recommends one. The contributor picks and says why.
   If they can't justify a choice, it goes under Open questions.
2. **One question at a time.** Don't send a list of ten questions. Ask one,
   get the decision, record it, then ask the next.
3. **Every option gets an example, pros and cons.** Show the user-facing code
   (TypeScript is enough) for each option. Give 2–3 concrete scenarios where
   they help: normal use, a mistake, an attacker or a cost surprise, and what
   happens under each option.
4. **Recommend one.** Say which option and why, in a sentence or two.
5. **Every AWS claim has a source.** Link the AWS doc page. "AWS recommends"
   without a link doesn't count.
6. **Record as you go.** Write each decision and its Why into the design doc
   as soon as it's made.

## Steps

### 1. Set out the component

From the contributor's description of what they want to build:

- the cloud and the component name (`anvil:<cloud>:<Component>`)
- the folder (`provider/<cloud>/<component>/`) and its planned files: the main
  file, `schema.json`, and one file per feature (see
  [README: Component layout](README.md#component-layout))
- the AWS resources it will create
- the design doc folder (`contributing/design/<component>/`)

Write the **Proposal** section of the design doc: what it is, who it's for, a
minimal example and a full example. Confirm it with the contributor before
researching.

### 2. Research

Run the briefs below. Each is independent: an agent that supports subagents
can run them in parallel, one subagent per brief; otherwise run them in
order. Each brief returns **findings with source links**, not decisions.

| Brief | Look up |
|---|---|
| **AWS service** | Current AWS docs and best practice for the service; the resources involved; quotas and limits; anything deprecated or changed recently |
| **Security** | The IAM actions each resource needs, and which only work on `*`; encryption options; network paths in and out; what the default settings expose; account-wide settings involved; Security Hub controls that apply (optional) |
| **Cost** | Price at idle, at the proposed defaults, and at the worst case; which options add cost; free-tier or cheaper alternatives |
| **Scaling** | How it behaves with more load or more than one copy; rollouts and updates; limits that are hit in practice |
| **Anvil patterns** | How existing components handle the same thing: grants, naming, `vpc` inputs, `schedule`, `import`, encryption, hatch. Read `contributing/README.md` (House rules) and the design docs in `contributing/design/` |

### 3. Condense

Bring the findings together into a short list of **decisions to make**,
grouped by pillar, and note which answers are already fixed by the house
rules (those aren't questions). Show the list to the contributor.

### 4. Decide, one question at a time

Go through the pillars in this order, using
[`question-bank.md`](question-bank.md):

1. Security and least privilege
2. Account-level effects and behaviour
3. Dev experience
4. Cost
5. Scaling
6. Grants: what can be granted to and from the component
7. Gaps: what the AWS service offers that the design leaves out, and why

For each decision, use this shape:

```markdown
**Decision N: <the question>**

Option A: <name>
<example code>
+ pro
- con

Option B: …

Scenarios: <2–3 short ones, with what happens under each option>

Recommendation: <option>, because <one or two sentences>.
```

### 5. Finish the design doc

- Every decision has its Why and its sources.
- **Testing plan:** what you'll deploy and check.
- **Open questions:** everything the contributor wasn't sure about.

Only then start the code.
