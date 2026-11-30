import { Rule, accessRole } from './rule';

/**
 * Suspended accounts do nothing. Break glass (OrganizationAccountAccessRole)
 * still gets in, so data can be recovered or cleaned up before closing.
 */
export const denyAll: Rule = {
  name: 'denyAll',
  target: 'suspended',
  blocks: 'everything, except break glass (OrganizationAccountAccessRole)',
  statements: () => [
    {
      Sid: 'DenyAll',
      Effect: 'Deny',
      Action: '*',
      Resource: '*',
      Condition: { ArnNotLike: { 'aws:PrincipalArn': accessRole } },
    },
  ],
};
