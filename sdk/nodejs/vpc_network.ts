// sdk/nodejs/vpc_network.ts
// Hand-written. Copied in from sdk/overlays/nodejs during gen-sdk.
//
// vpc.network: everything a VPC-placed component needs from the Vpc, as a
// plain object you can spread:
//
//   new anvil.aws.Ec2Instance('api', {
//     instanceType: 't4g.small',
//     vpc: { ...vpc.network, nat: { enabled: true } },
//   });

import * as pulumi from '@pulumi/pulumi';
import { Vpc } from './aws/vpc';
import { grantResourceArgs } from './grants';

/** What a VPC-placed component needs from a Vpc. Spread it into `vpc`. */
export interface VpcNetwork {
  vpcId: pulumi.Output<string>;
  privateSubnetIds: pulumi.Output<string[]>;
  /** Whether the Vpc has NAT. A plain value, read from the Vpc's inputs. */
  hasNat: boolean;
  /** Public IPs NAT traffic leaves from; credential pinning allows them. */
  natPublicIps: pulumi.Output<string[]>;
}

declare module './aws/vpc' {
  interface Vpc {
    /** vpcId, privateSubnetIds, hasNat and natPublicIps, to spread into a component's `vpc`. */
    readonly network: VpcNetwork;
  }
}

Object.defineProperty(Vpc.prototype, 'network', {
  configurable: true,
  get(this: Vpc): VpcNetwork {
    // Set for every Vpc built with new anvil.aws.Vpc(...); its args may be
    // undefined (new anvil.aws.Vpc('network') has no NAT).
    if (typeof (this as any).__anvilName !== 'string') {
      throw new Error(
        'Anvil: vpc.network needs a Vpc created with new anvil.aws.Vpc(...). Pass vpcId, privateSubnetIds, hasNat and natPublicIps yourself.'
      );
    }
    const args = grantResourceArgs(this) ?? {};
    if (pulumi.Output.isInstance(args.nat)) {
      throw new Error('Anvil: vpc.network needs the Vpc\'s nat as a plain value, to know whether it has NAT.');
    }
    return {
      vpcId: this.vpcId,
      privateSubnetIds: this.privateSubnetIds,
      hasNat: args.nat !== undefined && args.nat !== null,
      natPublicIps: this.natPublicIps,
    };
  },
});
