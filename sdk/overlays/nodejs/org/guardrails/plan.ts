// planGuardrails: which policies Org attaches, and where. Pure: no AWS calls.
// Every baseline rule is on; config only adds opt-in rules (allowedRegions).
// Weakening will live in run(ctx), see 06-guardrails.md.
import { PlannedOu } from '../ous/plan';
import { PlannedAccount } from '../accounts/plan';
import { coreAccount } from '../accounts/core';
import { Rule, RuleTarget } from './rules/rule';
import { protectAnvilRoles } from './rules/protectAnvilRoles';
import { protectAccessRole } from './rules/protectAccessRole';
import { denyMemberRoot } from './rules/denyMemberRoot';
import { denyRegionOptIn } from './rules/denyRegionOptIn';
import { denyAll } from './rules/denyAll';
import { protectBreakGlass } from './rules/protectBreakGlass';
import { allowedRegions } from './rules/allowedRegions';
import { OrgGuardrails } from './config';
import { policyDocument } from './policy';

/** Every baseline rule, in the order they're packed. */
export const baselineRules: Rule[] = [
  protectAnvilRoles,
  protectAccessRole,
  denyMemberRoot,
  denyRegionOptIn,
  denyAll,
  protectBreakGlass,
];

/** One SCP Org creates and attaches. */
export interface PlannedPolicy {
  /** Policy name in AWS, and its name in state. */
  name: string;
  target: RuleTarget;
  rules: Rule[];
}

const policyNames: Record<RuleTarget, string> = {
  root: 'anvil-baseline',
  suspended: 'anvil-suspended',
  emergency: 'anvil-break-glass',
};

/** The opt-in rules `guardrails` in config turns on. */
export function optInRules(guardrails: OrgGuardrails | undefined): Rule[] {
  if (guardrails === undefined) return [];
  if (typeof guardrails !== 'object' || guardrails === null || Array.isArray(guardrails)) {
    throw new Error('guardrails must be an object, e.g. { allowedRegions: { regions: [\'ap-southeast-2\'] } }.');
  }
  for (const key of Object.keys(guardrails)) {
    if (key !== 'allowedRegions') {
      throw new Error(`guardrails: unknown rule '${key}'. Available: allowedRegions.`);
    }
  }
  return guardrails.allowedRegions === undefined ? [] : [allowedRegions(guardrails.allowedRegions)];
}

/**
 * Packs the baseline into one policy per target; an opt-in rule with its own
 * `policy` name gets a policy of its own. Suspended's policy needs a
 * Suspended OU, and the break-glass policy an emergency account; without
 * them those policies are skipped. Every policy's size is checked here, so
 * an oversized one fails preview before anything changes.
 */
export function planGuardrails(ous: PlannedOu[], accounts: PlannedAccount[], guardrails?: OrgGuardrails): PlannedPolicy[] {
  const has: Record<RuleTarget, boolean> = {
    root: true,
    suspended: ous.some((o) => o.path === 'Suspended'),
    emergency: coreAccount(accounts, 'emergency') !== undefined,
  };
  const all = [...baselineRules, ...optInRules(guardrails)];
  const planned: PlannedPolicy[] = [];
  for (const target of ['root', 'suspended', 'emergency'] as RuleTarget[]) {
    if (!has[target]) continue;
    const packed = all.filter((r) => r.target === target && r.policy === undefined);
    if (packed.length > 0) planned.push({ name: policyNames[target], target, rules: packed });
    for (const r of all.filter((r) => r.target === target && r.policy !== undefined)) {
      planned.push({ name: r.policy as string, target, rules: [r] });
    }
  }
  // An account ID is always 12 digits, so a placeholder sizes the policy exactly.
  const ctx = { emergencyAccountId: has.emergency ? '000000000000' : undefined };
  for (const p of planned) policyDocument(p.name, p.rules, ctx);
  return planned;
}
