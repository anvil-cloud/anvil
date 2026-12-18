export interface Grant {
  /** TS method name, e.g. "grantRead" — Python derived automatically via camelCase → snake_case */
  method: string;
  /** IAM actions, e.g. ["s3:GetObject", "s3:ListBucket"] */
  actions: string[];
  /** Marks as escape hatch — logs warning if no justification provided */
  isFullAccess?: boolean;
  /**
   * Actions AWS only accepts on Resource "*" (e.g. ecr:GetAuthorizationToken,
   * ec2:DescribeInstances). They go in a second policy, named
   * `<grant>-unscoped`. Requires unscopedReason.
   */
  unscopedActions?: string[];
  /** Why unscopedActions can't be scoped. Emitted as a comment in the SDKs. */
  unscopedReason?: string;
}

export interface GrantConfig {
  /** Path relative to sdk/nodejs/, e.g. "aws/bucket.ts" */
  tsFile: string;
  /** Path relative to sdk/python/anvil_cloud/, e.g. "aws/bucket.py" */
  pyFile: string;
  /** Generated class name to patch, e.g. "Bucket" */
  className: string;
  /** Property on class that holds the resource ARN, e.g. "arn" */
  arnProperty: string;
  /**
   * The VPC endpoint service these grants go through, e.g. "sqs". Grants that
   * pass an `endpoint` are checked against it. Matches VpcEndpoint's `service`.
   * Omit when one endpoint can't carry the grant (ECR needs ecr.api, ecr.dkr
   * and S3): the grant then rejects the endpoint option.
   */
  endpointService?: string;
  /** Whether grant methods accept path scoping, e.g. ["uploads/*"] */
  supportsPaths: boolean;
  /**
   * Scope to the resource ARN only, without `<arn>/*`. For resources with no
   * sub-resources in IAM (an ECR repository, an EC2 instance).
   */
  baseArnOnly?: boolean;
  supportsIndexes?: boolean;
  /** Grant methods to inject on this resource */
  grants: Grant[];
}

export interface DynamoGrantOptions {
  indexes?: string[];
  justification?: string;
  endpoint?: unknown;
}

export interface GrantTargetConfig {
  /** Path relative to sdk/nodejs/ */
  tsFile: string;
  /** Path relative to sdk/python/anvil_cloud/ */
  pyFile: string;
  /** Generated class name to patch */
  className: string;
  /** TS property name for IAM role ARN, e.g. "roleArn" */
  roleArnProperty: string;
  /** Python property name for IAM role ARN, e.g. "role_arn" */
  pyRoleArnProperty: string;
  /**
   * TS property for the security group on the target's ENIs, e.g.
   * "securityGroupId". Omit for targets that never run in a VPC (WebFunction):
   * they get no grantSecurityGroupId, so grants through a VPC endpoint are
   * rejected for them.
   */
  securityGroupIdProperty?: string;
  /** Python counterpart, e.g. "security_group_id". Omit with securityGroupIdProperty. */
  pySecurityGroupIdProperty?: string;
}

/**
 * CustomGrantConfig is for resources with non-standard grant patterns
 * that can't be expressed by the generic generators. The method body
 * is provided as raw TS/Python strings.
 */
export interface CustomGrantConfig {
  tsFile: string;
  pyFile: string;
  // Generated class the method is added to, e.g. 'DSQL'.
  className: string;
  detectMethod: string;
  // Declaration-merged method signature, e.g. `grantX(target: grants.GrantTarget, opts: {...}): void;`.
  // Must match tsMethod's parameters — this is what callers are type-checked against.
  tsSignature: string;
  tsMethod: string;
  pyMethod: string;
  tsImports?: string[];
  tsPropertyDeclarations?: string[];
  tsResourceInputs?: string[];
  // Python counterparts. Without these, a custom grant whose body references an
  // injected output (e.g. DSQL.roles_table_name) compiles in TS but raises
  // AttributeError in Python. pyMethod handles imports via a local `from ...`.
  pyPropertyDeclarations?: string[]; // class-level @property getters (full indentation)
  pyResourceInputs?: string[]; // `__props__.__dict__["x"] = None` lines for _internal_init
}

/**
 * GrantMapConfig is for resources where the ARN property is
 * Output<Record<string, string>> rather than Output<string>.
 * Used when a component exposes multiple ARNs keyed by region
 * (e.g. DSQL clusterArns). The grant method iterates all values
 * in the map and scopes the IAM policy to every ARN.
 */
export interface GrantMapConfig {
  /** Path relative to sdk/nodejs/, e.g. "aws/dsql.ts" */
  tsFile: string;
  /** Path relative to sdk/python/anvil_cloud/, e.g. "aws/dsql.py" */
  pyFile: string;
  /** Generated class name to patch, e.g. "DSQL" */
  className: string;
  /** Property on class that holds the ARN map, e.g. "clusterArns" */
  arnMapProperty: string;
  /** Python snake_case property name, e.g. "cluster_arns" */
  pyArnMapProperty: string;
  /** Grant methods to inject on this resource */
  grants: Grant[];
}
