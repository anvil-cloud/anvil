// planGuardrails: which baseline policies Org attaches, and where. Pure: no
// AWS calls. Every baseline rule is on; there's nothing to configure yet
// (weakening will live in run(ctx), see 06-guardrails.md).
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

/**
 * Packs the baseline into one policy per target. Suspended's policy needs a
 * Suspended OU, and the break-glass policy an emergency account; without
 * them those policies are skipped.
 */
export function planGuardrails(ous: PlannedOu[], accounts: PlannedAccount[]): PlannedPolicy[] {
  const has: Record<RuleTarget, boolean> = {
    root: true,
    suspended: ous.some((o) => o.path === 'Suspended'),
    emergency: coreAccount(accounts, 'emergency') !== undefined,
  };
  const planned: PlannedPolicy[] = [];
  for (const target of ['root', 'suspended', 'emergency'] as RuleTarget[]) {
    const rules = baselineRules.filter((r) => r.target === target);
    if (has[target] && rules.length > 0) {
      planned.push({ name: policyNames[target], target, rules });
    }
  }
  return planned;
}
