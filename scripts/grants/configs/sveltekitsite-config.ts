import { GrantTargetConfig } from '../types';

// SvelteKitSite is a grant target only: other resources grant to its server's
// execution role (the event Lambda's or the Web Function's, per compute). The
// server never runs in a VPC, so it has no security group and can't take
// grants through a VPC endpoint.
export const SVELTEKITSITE_GRANT_TARGET_CONFIG: GrantTargetConfig = {
  tsFile: 'aws/svelteKitSite.ts',
  pyFile: 'aws/svelte_kit_site.py',
  className: 'SvelteKitSite',
  roleArnProperty: 'roleArn',
  pyRoleArnProperty: 'role_arn',
};
