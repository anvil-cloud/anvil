// createGuardrails: creates the planned SCPs and attaches them.
import * as pulumi from '@pulumi/pulumi';
import * as aws from '@pulumi/aws';
import { PlannedPolicy } from './plan';
import { policyDocument } from './policy';

export interface GuardrailTargets {
  rootId: string;
  ouIds: Record<string, pulumi.Output<string>>;
  /** The emergency account's ID, when the org has one. */
  emergencyAccountId?: pulumi.Output<string>;
}

/**
 * One SCP and its attachment as an Anvil component, so `anvil org preview`
 * lists it by name ("Guardrail  anvil-baseline") like OUs and accounts; the
 * AWS resources underneath show with --verbose.
 */
class Guardrail extends pulumi.ComponentResource {
  public readonly id: pulumi.Output<string>;

  constructor(
    p: PlannedPolicy,
    content: pulumi.Output<string>,
    targetId: pulumi.Input<string>,
    provider: pulumi.ProviderResource
  ) {
    super('anvil:org:Guardrail', p.name, {}, {});
    const policy = new aws.organizations.Policy(
      p.name,
      {
        name: p.name,
        type: 'SERVICE_CONTROL_POLICY',
        description: `Anvil Org ${p.rules.some((r) => r.policy !== undefined) ? 'guardrail' : 'baseline'}: ${p.rules.map((r) => r.name).join(', ')}. Managed by anvil org.`,
        content,
      },
      { parent: this, provider }
    );
    new aws.organizations.PolicyAttachment(`${p.name}-attachment`, { policyId: policy.id, targetId }, { parent: this, provider });
    this.id = policy.id;
    this.registerOutputs({ id: this.id });
  }
}

/** Returns each policy's id by name, for outputs. */
export function createGuardrails(
  planned: PlannedPolicy[],
  targets: GuardrailTargets,
  provider: pulumi.ProviderResource
): Record<string, pulumi.Output<string>> {
  const ids: Record<string, pulumi.Output<string>> = {};
  const emergency = targets.emergencyAccountId ?? pulumi.output(undefined as string | undefined);
  for (const p of planned) {
    const content = emergency.apply((emergencyAccountId) => policyDocument(p.name, p.rules, { emergencyAccountId }));
    const targetId =
      p.target === 'root'
        ? pulumi.output(targets.rootId)
        : p.target === 'suspended'
          ? targets.ouIds['Suspended']
          : (targets.emergencyAccountId as pulumi.Output<string>);
    ids[p.name] = new Guardrail(p, content, targetId, provider).id;
  }
  return ids;
}
