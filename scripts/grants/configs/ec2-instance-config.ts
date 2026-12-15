import { GrantConfig, GrantTargetConfig } from '../types';

export const EC2_INSTANCE_GRANT_CONFIG: GrantConfig = {
  tsFile: 'aws/ec2Instance.ts',
  pyFile: 'aws/ec2_instance.py',
  className: 'Ec2Instance',
  arnProperty: 'arn',
  endpointService: 'ec2',
  supportsPaths: false,
  baseArnOnly: true,
  grants: [
    {
      // For whatever starts and stops the instance on a schedule or on demand,
      // e.g. stopping dev or standby instances outside working hours.
      method: 'grantStartStop',
      actions: ['ec2:StartInstances', 'ec2:StopInstances'],
      unscopedActions: ['ec2:DescribeInstances'],
      unscopedReason:
        'ec2:DescribeInstances has no resource-level permissions, so AWS only accepts Resource "*". It is read-only and lets the caller see the instance state and IP.',
    },
  ],
};

// An Ec2Instance is also a grant target: other resources grant to its instance
// role. It always runs in a VPC, so it can take grants through VPC endpoints.
export const EC2_INSTANCE_GRANT_TARGET_CONFIG: GrantTargetConfig = {
  tsFile: 'aws/ec2Instance.ts',
  pyFile: 'aws/ec2_instance.py',
  className: 'Ec2Instance',
  roleArnProperty: 'roleArn',
  pyRoleArnProperty: 'role_arn',
  securityGroupIdProperty: 'securityGroupId',
  pySecurityGroupIdProperty: 'security_group_id',
};
