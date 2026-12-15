import { GrantTargetConfig } from '../types';

// A Role is a grant target only: other resources grant to the role itself.
// It has no network interfaces, so it can't take grants through a VPC endpoint.
export const ROLE_GRANT_TARGET_CONFIG: GrantTargetConfig = {
  tsFile: 'aws/role.ts',
  pyFile: 'aws/role.py',
  className: 'Role',
  roleArnProperty: 'arn',
  pyRoleArnProperty: 'arn',
};
