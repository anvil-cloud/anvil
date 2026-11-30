import { Rule, automationRole } from './rule';

/** What break-glass users may do in the emergency account: sign in, look after their own password and MFA, and switch into OrganizationAccountAccessRole. */
const breakGlassActions = [
  'sts:AssumeRole',
  'sts:GetCallerIdentity',
  'iam:ChangePassword',
  'iam:GetAccountPasswordPolicy',
  'iam:GetAccountSummary',
  'iam:GetLoginProfile',
  'iam:GetUser',
  'iam:ListAccountAliases',
  'iam:ListMFADevices',
  'iam:ListVirtualMFADevices',
  'iam:CreateVirtualMFADevice',
  'iam:DeleteVirtualMFADevice',
  'iam:EnableMFADevice',
  'iam:DeactivateMFADevice',
  'iam:ResyncMFADevice',
];

/** IAM writes root may make, and only on break-glass users and MFA devices. */
const iamWrites = [
  'iam:Add*', 'iam:Attach*', 'iam:Change*', 'iam:Create*', 'iam:Deactivate*', 'iam:Delete*',
  'iam:Detach*', 'iam:Enable*', 'iam:Put*', 'iam:Remove*', 'iam:Reset*', 'iam:Resync*',
  'iam:Set*', 'iam:Tag*', 'iam:Untag*', 'iam:Update*', 'iam:Upload*',
];

/**
 * The emergency account holds break glass and nothing else. Attached to that
 * account only; can't be weakened.
 * - break-glass-* users: sign in, own password and MFA, switch into
 *   OrganizationAccountAccessRole in other accounts. Nothing else.
 * - root: manages the break-glass-* users (and their MFA). Nothing else.
 * - anvil-org-automation: exempt, to keep Org's own setup here (its role,
 *   the break-glass role, removing default VPCs; alert rules later).
 */
export const protectBreakGlass: Rule = {
  name: 'protectBreakGlass',
  target: 'emergency',
  blocks: 'anything but break-glass users, their password and MFA, and switching into OrganizationAccountAccessRole',
  statements: (ctx) => {
    const id = ctx.emergencyAccountId ?? '*';
    const root = `arn:aws:iam::${id}:root`;
    return [
      {
        Sid: 'BreakGlassOnly',
        Effect: 'Deny',
        NotAction: breakGlassActions,
        Resource: '*',
        Condition: { ArnNotLike: { 'aws:PrincipalArn': [root, automationRole] } },
      },
      {
        Sid: 'SwitchOnlyIntoAccessRole',
        Effect: 'Deny',
        Action: 'sts:AssumeRole',
        NotResource: 'arn:aws:iam::*:role/OrganizationAccountAccessRole',
        Condition: { ArnNotLike: { 'aws:PrincipalArn': automationRole } },
      },
      {
        Sid: 'RootOnlyIam',
        Effect: 'Deny',
        NotAction: ['iam:*', 'sts:GetCallerIdentity'],
        Resource: '*',
        Condition: { ArnLike: { 'aws:PrincipalArn': root } },
      },
      {
        Sid: 'RootOnlyBreakGlassUsers',
        Effect: 'Deny',
        Action: iamWrites,
        NotResource: [`arn:aws:iam::${id}:user/break-glass-*`, `arn:aws:iam::${id}:mfa/*`],
        Condition: { ArnLike: { 'aws:PrincipalArn': root } },
      },
    ];
  },
};
