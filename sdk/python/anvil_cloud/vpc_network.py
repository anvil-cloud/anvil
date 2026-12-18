# sdk/python/anvil_cloud/vpc_network.py
# Hand-written. Copied in from sdk/overlays/python during gen-sdk.
#
# vpc.network: everything a VPC-placed component needs from the Vpc, as a
# dict you can unpack:
#
#   anvil.aws.Ec2Instance("api",
#       instance_type="t4g.small",
#       vpc={**vpc.network, "nat": {"enabled": True}})

import pulumi

from .aws.vpc import Vpc
from . import grants


def _network(self) -> dict:
    """vpc_id, private_subnet_ids, has_nat and nat_public_ips, to unpack into a
    component's ``vpc``. has_nat is a plain value read from the Vpc's inputs."""
    if grants.grant_resource_args(self) is None:
        raise ValueError(
            "Anvil: vpc.network needs a Vpc created with anvil.aws.Vpc(...). "
            "Pass vpc_id, private_subnet_ids, has_nat and nat_public_ips yourself."
        )
    nat = grants.ctor_input(self, "nat")
    if isinstance(nat, pulumi.Output):
        raise ValueError("Anvil: vpc.network needs the Vpc's nat as a plain value, to know whether it has NAT.")
    return {
        "vpc_id": self.vpc_id,
        "private_subnet_ids": self.private_subnet_ids,
        "has_nat": nat is not None,
        "nat_public_ips": self.nat_public_ips,
    }


Vpc.network = property(_network)
