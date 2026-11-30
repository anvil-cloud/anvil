import { Rule } from './rule';

/**
 * Member root users can't act. AWS's own root-recovery sessions
 * (sts:AssumeRoot) carry aws:AssumedRoot and pass, as in Control Tower's root
 * guardrail. The emergency account's root is left to protectBreakGlass,
 * which lets it manage the break-glass users and nothing else.
 */
export const denyMemberRoot: Rule = {
  name: 'denyMemberRoot',
  target: 'root',
  blocks: 'member root users acting (root recovery sessions still work)',
  statements: (ctx) => [
    {
      Sid: 'DenyMemberRoot',
      Effect: 'Deny',
      Action: '*',
      Resource: '*',
      Condition: {
        ArnLike: { 'aws:PrincipalArn': 'arn:aws:iam::*:root' },
        Null: { 'aws:AssumedRoot': 'true' },
        ...(ctx.emergencyAccountId ? { StringNotEquals: { 'aws:PrincipalAccount': ctx.emergencyAccountId } } : {}),
      },
    },
  ],
};
