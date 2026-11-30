import { Rule, accessRole, automationRole, roleWriteActions } from './rule';

/**
 * Nobody but anvil-org-automation creates, changes or deletes role/anvil-*,
 * so Org can't be locked out of an account and the name can't be faked.
 * OrganizationAccountAccessRole is also allowed: it's break glass, and the
 * import bootstrap creates anvil-org-automation through it.
 */
export const protectAnvilRoles: Rule = {
  name: 'protectAnvilRoles',
  target: 'root',
  blocks: "changing role/anvil-* (only anvil-org-automation can)",
  statements: () => [
    {
      Sid: 'ProtectAnvilRoles',
      Effect: 'Deny',
      Action: roleWriteActions,
      Resource: 'arn:aws:iam::*:role/anvil-*',
      Condition: { ArnNotLike: { 'aws:PrincipalArn': [automationRole, accessRole] } },
    },
  ],
};
