import { CustomGrantConfig, GrantConfig, GrantTargetConfig } from '../types';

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
      // e.g. stopping dev or standby instances outside working hours. Start and
      // stop only: ec2:DescribeInstances is only grantable on "*" (every
      // instance in the account), so it is left to the caller's own role.
      method: 'grantStartStop',
      actions: ['ec2:StartInstances', 'ec2:StopInstances'],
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

// Network access to the instance: one-way SG rules from the target's security
// group to the instance's, on ports the instance declares in `ports`. No IAM.
// Shared with AutoScalingGroup, whose boxes take the same network grant.
export const networkAccessGrant = (
  tsFile: string,
  pyFile: string,
  className: string
): CustomGrantConfig => ({
  tsFile,
  pyFile,
  className,
  detectMethod: 'grantNetworkAccess',
  tsSignature: 'grantNetworkAccess(target: grants.GrantTarget, opts: { ports: number[] }): void;',
  tsMethod: `
    /**
     * Lets the target reach this resource's boxes on the given TCP ports: ingress on
     * this resource's security group from the target's, and egress on the
     * target's to this resource's. Network only: no IAM.
     *
     * Every port must be in this resource's \`ports\`.
     *
     * @example
     *   const api = new anvil.aws.Ec2Instance('api', { ..., ports: [8080] });
     *   api.grantNetworkAccess(worker, { ports: [8080] });
     */
    public grantNetworkAccess(target: grants.GrantTarget, opts: { ports: number[] }): void {
        const name = this.__name;
        const ports = opts?.ports ?? [];
        if (ports.length === 0) {
            throw new Error(\`Anvil grant: \${name}.grantNetworkAccess(\${target.grantName()}) needs ports, e.g. { ports: [8080] }.\`);
        }
        const declared = grants.grantResourceArgs(this)?.ports;
        if (pulumi.Output.isInstance(declared)) {
            throw new Error(\`Anvil grant: \${name}.grantNetworkAccess needs ports on \${name} as a plain list.\`);
        }
        const open: number[] = declared ?? [];
        const missing = ports.filter((p) => !open.includes(p));
        if (missing.length > 0) {
            throw new Error(
                \`Anvil grant: \${name} doesn't listen on \${missing.join(', ')}. Add them to \${name}'s ports (now [\${open.join(', ')}]).\`
            );
        }
        for (const port of new Set(ports)) {
            grants.connectToEndpoint(name, this.securityGroupId, target, port);
        }
    }`,
  pyMethod: `
    def grant_network_access(self, target: "grants.GrantTarget", ports: list = None) -> None:
        """Lets the target reach this resource's boxes on the given TCP ports: ingress on
        this resource's security group from the target's, and egress on the
        target's to this resource's. Network only: no IAM.

        Every port must be in this resource's \`\`ports\`\`.

        Args:
            target: The compute resource that connects to this resource.
            ports: TCP ports, e.g. [8080].
        """
        name = self._name
        ports = ports or []
        if not ports:
            raise ValueError(
                f"Anvil grant: {name}.grant_network_access({target.grant_name()}) needs ports, e.g. ports=[8080]."
            )
        declared = grants.ctor_input(self, "ports")
        if isinstance(declared, pulumi.Output):
            raise ValueError(f"Anvil grant: {name}.grant_network_access needs ports on {name} as a plain list.")
        open_ports = list(declared or [])
        missing = [p for p in ports if p not in open_ports]
        if missing:
            raise ValueError(
                f"Anvil grant: {name} doesn't listen on {', '.join(map(str, missing))}. "
                f"Add them to {name}'s ports (now {open_ports})."
            )
        for port in dict.fromkeys(ports):
            grants.connect_to_endpoint(name, self.security_group_id, target, port)`,
});

export const EC2_INSTANCE_CUSTOM_GRANT_CONFIG = networkAccessGrant(
  'aws/ec2Instance.ts',
  'aws/ec2_instance.py',
  'Ec2Instance'
);
