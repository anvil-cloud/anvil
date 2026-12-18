import { GrantTargetConfig } from '../types';
import { networkAccessGrant } from './ec2-instance-config';

// An AutoScalingGroup is a grant target: other resources grant to its boxes'
// role. It always runs in a VPC, so it can take grants through VPC endpoints.
// It has no IAM grants of its own (start and stop are its schedules).
export const AUTOSCALING_GROUP_GRANT_TARGET_CONFIG: GrantTargetConfig = {
  tsFile: 'aws/autoScalingGroup.ts',
  pyFile: 'aws/auto_scaling_group.py',
  className: 'AutoScalingGroup',
  roleArnProperty: 'roleArn',
  pyRoleArnProperty: 'role_arn',
  securityGroupIdProperty: 'securityGroupId',
  pySecurityGroupIdProperty: 'security_group_id',
};

// grantNetworkAccess: callers reach the group's boxes on its declared ports.
export const AUTOSCALING_GROUP_CUSTOM_GRANT_CONFIG = networkAccessGrant(
  'aws/autoScalingGroup.ts',
  'aws/auto_scaling_group.py',
  'AutoScalingGroup'
);
