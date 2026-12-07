import { GrantTargetConfig } from '../types';

// WebFunction is a grant target only: other resources grant to its execution
// role. It never runs in a VPC (no network connector support yet), so it has
// no security group and can't take grants through a VPC endpoint.
export const WEBFUNCTION_GRANT_TARGET_CONFIG: GrantTargetConfig = {
  tsFile: 'aws/webFunction.ts',
  pyFile: 'aws/web_function.py',
  className: 'WebFunction',
  roleArnProperty: 'roleArn',
  pyRoleArnProperty: 'role_arn',
};
