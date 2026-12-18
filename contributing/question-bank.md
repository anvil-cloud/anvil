# Question bank

What a maintainer asks before a component is merged. Answer every question
that applies in the design doc. For any that don't, say "not applicable" and
why.

## 1. Security and least privilege

- What IAM actions does each role get, and on which resources? List every
  statement. Which ones are on `*`, and why can't they be scoped?
- Is any AWS managed policy attached? Write the minimal policy instead and
  show it.
- Does every role start empty, with access only from grants? Which
  permissions does the component add to wire its own resources together, and
  are they scoped to those resources?
- What can reach the resource, and what can it reach? Which network paths or
  public endpoints are open by default? Does any setting open something as a
  side effect of doing something else?
- Can its credentials, tokens or data be used from somewhere they shouldn't
  be?
- What's encrypted, at rest and in transit? With which key: AWS-managed, the
  user's own, or one Anvil creates? Who can use the key?
- Which security defaults can be turned off through the `hatch`, and what
  happens then (a warning, or a required justification)?
- What's the user's responsibility rather than Anvil's, and how do the docs
  say so?
- Optional: which Security Hub controls apply, and do the defaults pass?

## 2. Account-level effects and behaviour

- Does it read or depend on any account-wide setting? Apps never change one.
  What does preview warn, and what fix does it name?
- Does anything add cost or change behaviour? Is it opt-in?
- Which changes replace a resource or lose data? Does preview fail or warn,
  and is the replacement an explicit step by the user?
- Which choices belong to the user, so that Anvil shouldn't make or validate
  them?
- What happens on destroy? What's retained, snapshotted or deleted?

## 3. Dev experience

- Show the minimal example and the full example. Is the minimal one really
  minimal, with no empty args?
- Show a code example for every option, not a prose description.
- Do field names match other components, so a shared object spreads into
  both? Are inputs plain values and ARNs, never another component?
- What fails at preview rather than at deploy or at runtime? Do the error
  messages say how to fix it?
- What outputs will people need next (IDs, ARNs, names, endpoints)?
- Are schedules `schedule: { cron, timezone }`? Is adopting an existing
  resource an `import` field?
- Is anything a preset or magic where explicit boilerplate would be clearer?

## 4. Cost

- What does it cost when idle, at the defaults, and at the worst case? Give
  numbers, with a link to the pricing page.
- Which options add cost (monitoring, logs, extra copies, data transfer,
  keys)? Are they opt-in?
- Is there a cheaper choice the user can make, and is it documented?
- Is there a default that should be the user's choice instead (a size, a
  tier, a retention period)?

## 5. Scaling

- How does it behave with more load, or with more than one copy?
- Does scaling belong in this component or in a separate one?
- How are updates rolled out? Is there downtime by default?
- Which quotas or limits can a user hit?

## 6. Grants

- What can other resources be granted on this component? Which actions does
  each grant give, and on what?
- Can this component receive grants (does it have a role)? Through VPC
  endpoints?
- Does each grant give access only to this resource? Any unscoped action must
  be one the grant can't work without and that grants nothing on its own.
- For network grants: which ports, and are they one-way rules only?

## 7. Verification and gaps

- Is every AWS claim linked to an AWS doc page?
- What did you deploy, and what did you check?
- What does the AWS service offer that the design leaves out, and why?
- What's left for later? List it as follow-ups.
