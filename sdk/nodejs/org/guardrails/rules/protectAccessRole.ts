import { Rule, automationRole, roleWriteActions } from './rule';

/**
 * OrganizationAccountAccessRole is break glass: only anvil-org-automation
 * creates it or resets its trust. Can't be weakened.
 */
export const protectAccessRole: Rule = {
  name: 'protectAccessRole',
  target: 'root',
  blocks: 'changing OrganizationAccountAccessRole, the break-glass role',
  statements: () => [
    {
      Sid: 'ProtectAccessRole',
      Effect: 'Deny',
      Action: roleWriteActions,
      Resource: 'arn:aws:iam::*:role/OrganizationAccountAccessRole',
      Condition: { ArnNotLike: { 'aws:PrincipalArn': automationRole } },
    },
  ],
};
