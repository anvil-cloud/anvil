// What every guardrail rule file exports. Each rule is one or more SCP
// statements (one Sid per statement) plus where it's attached and a line
// for preview. Design: contributing/design/org/06-guardrails.md.

/** Where a rule's policy is attached. */
export type RuleTarget = 'root' | 'suspended' | 'emergency';

/** Facts a rule's statements depend on, resolved at deploy. */
export interface RuleContext {
  /** The emergency account's ID, when the org has one. */
  emergencyAccountId?: string;
}

export interface Rule {
  /** The rule's name, as preview and the spec call it. */
  name: string;
  target: RuleTarget;
  /** One line: what it blocks. */
  blocks: string;
  statements(ctx: RuleContext): Record<string, unknown>[];
  /**
   * Its own SCP's name, for a rule that doesn't pack into its target's
   * baseline policy (an opt-in rule the org may already have by hand, so it
   * can be swapped one for one).
   */
  policy?: string;
  /** Preview lines under the rule's name, as [label, text]. */
  preview?: [string, string][];
}

/** Anvil's one exempt principal, by exact role name in every account. */
export const automationRole = 'arn:aws:iam::*:role/anvil-org-automation';
/** Break glass: the role the emergency account's users switch into. */
export const accessRole = 'arn:aws:iam::*:role/OrganizationAccountAccessRole';

/** IAM actions that create, change or delete a role. */
export const roleWriteActions = [
  'iam:AttachRolePolicy',
  'iam:CreateRole',
  'iam:DeleteRole',
  'iam:DeleteRolePermissionsBoundary',
  'iam:DeleteRolePolicy',
  'iam:DetachRolePolicy',
  'iam:PutRolePermissionsBoundary',
  'iam:PutRolePolicy',
  'iam:TagRole',
  'iam:UntagRole',
  'iam:UpdateAssumeRolePolicy',
  'iam:UpdateRole',
  'iam:UpdateRoleDescription',
];
