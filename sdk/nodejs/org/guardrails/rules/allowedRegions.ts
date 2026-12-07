import { Rule } from './rule';
import { AllowedRegionsConfig } from '../config';

/**
 * Global services: their requests are signed as us-east-1 (or another fixed
 * region) whatever region the caller works in, so a plain region deny breaks
 * them. Always exempt; not configurable. Based on AWS's example region-deny
 * SCP and Control Tower's region deny, plus what the console needs to work
 * from any region: sign-in and Identity Center, CloudWatch and CloudWatch
 * Logs reads (CloudFront and billing metrics, CloudFront Function logs live
 * in us-east-1), KMS, Config, Access Analyzer, Service Quotas and
 * CloudShell. Log reads only: log-group writes outside `regions` stay denied
 * (see UsEast1OnlyExemptLogGroups). ACM and WAFv2 are allowed in us-east-1
 * only, by the usEast1 settings.
 */
export const globalServiceActions = [
  'access-analyzer:*',
  'account:*',
  'aws-marketplace:*',
  'aws-marketplace-management:*',
  'aws-portal:*',
  'billing:*',
  'budgets:*',
  'ce:*',
  'cloudfront:*',
  'cloudshell:*',
  'cloudwatch:BatchGet*',
  'cloudwatch:Describe*',
  'cloudwatch:GenerateQuery',
  'cloudwatch:Get*',
  'cloudwatch:List*',
  'config:*',
  'consolidatedbilling:*',
  'cur:*',
  'directconnect:*',
  'ec2:DescribeRegions',
  'ec2:DescribeTransitGateways',
  'ec2:DescribeVpnGateways',
  'freetier:*',
  'globalaccelerator:*',
  'health:*',
  'iam:*',
  'identitystore:*',
  'identitystore-auth:*',
  'invoicing:*',
  'kms:*',
  'logs:Describe*',
  'logs:FilterLogEvents',
  'logs:Get*',
  'logs:List*',
  'logs:StartLiveTail',
  'logs:StartQuery',
  'logs:StopLiveTail',
  'logs:StopQuery',
  'networkmanager:*',
  'notifications:*',
  'notifications-contacts:*',
  'organizations:*',
  'payments:*',
  'pricing:*',
  'route53:*',
  'route53domains:*',
  'route53-recovery-cluster:*',
  'route53-recovery-control-config:*',
  'route53-recovery-readiness:*',
  's3:GetAccountPublicAccessBlock',
  's3:ListAllMyBuckets',
  's3:ListMultiRegionAccessPoints',
  's3:PutAccountPublicAccessBlock',
  'savingsplans:*',
  'servicequotas:*',
  'shield:*',
  'signin:*',
  'sso:*',
  'sso-directory:*',
  'sso-oauth:*',
  'sts:*',
  'support:*',
  'supportapp:*',
  'supportplans:*',
  'sustainability:*',
  'tag:GetResources',
  'tax:*',
  'trustedadvisor:*',
];

/** What CloudFront-scope WAF needs from CloudWatch Logs in us-east-1, beyond the log reads every region gets. */
const wafLogActions = [
  'logs:CreateLogGroup',
  'logs:DeleteLogGroup',
  'logs:*RetentionPolicy',
  'logs:Tag*', // TagResource, TagLogGroup
  'logs:Untag*',
  'logs:*LogDelivery',
  'logs:*ResourcePolicy',
];
/** What Lambda@Edge's execution role does to log its runs. */
const edgeLogActions = ['logs:CreateLogGroup', 'logs:CreateLogStream', 'logs:PutLogEvents'];
/**
 * The log-group writes limited to the exempt log groups in us-east-1. Writes
 * only, named exactly: reads (Describe*, Get*, List*, …) are exempt
 * everywhere and must not match here.
 */
const logGroupWriteActions = [
  'logs:CreateLogGroup',
  'logs:DeleteLogGroup',
  'logs:*RetentionPolicy',
  'logs:Tag*',
  'logs:Untag*',
  'logs:CreateLogStream',
  'logs:PutLogEvents',
];
/** WAF only delivers to log groups named aws-waf-logs-*. */
const wafLogGroups = 'arn:aws:logs:*:*:log-group:aws-waf-logs-*';
/** Lambda@Edge logs to /aws/lambda/us-east-1.<function> in the region it ran in. */
const edgeLogGroups = 'arn:aws:logs:*:*:log-group:/aws/lambda/us-east-1.*';
/** Lambda actions an edge function never needs: with these denied, a us-east-1 function can only be run by CloudFront. */
const nonEdgeLambdaActions = [
  'lambda:AddPermission',
  'lambda:CreateEventSourceMapping',
  'lambda:CreateFunctionUrlConfig',
  'lambda:InvokeAsync',
  'lambda:InvokeFunction',
  'lambda:InvokeFunctionUrl',
];

const usEast1 = 'us-east-1';
/** A region name: two letters, then words, then a number (us-gov-west-1, ap-southeast-2). */
const regionPattern = /^[a-z]{2}(-[a-z]+)+-\d+$/;

/** The settings with their defaults filled in. */
export interface AllowedRegionsPlan {
  regions: string[];
  acm: boolean;
  waf: boolean;
  lambdaEdge: boolean;
}

/** Checks `guardrails.allowedRegions` and fills in defaults. Errors say what to fix. */
export function planAllowedRegions(cfg: AllowedRegionsConfig): AllowedRegionsPlan {
  const where = 'guardrails.allowedRegions';
  if (typeof cfg !== 'object' || cfg === null || Array.isArray(cfg)) {
    throw new Error(`${where} must be an object, e.g. { regions: ['ap-southeast-2'] }.`);
  }
  for (const key of Object.keys(cfg)) {
    if (key !== 'regions' && key !== 'usEast1') {
      throw new Error(`${where}: unknown setting '${key}'. It takes regions and usEast1.`);
    }
  }
  if (!Array.isArray(cfg.regions) || cfg.regions.length === 0) {
    throw new Error(`${where}.regions must list at least one region, e.g. ['ap-southeast-2'].`);
  }
  const seen = new Set<string>();
  for (const r of cfg.regions) {
    if (typeof r !== 'string' || !regionPattern.test(r)) {
      throw new Error(`${where}.regions: '${r}' isn't a region name. Write it as AWS does, e.g. 'ap-southeast-2'.`);
    }
    if (seen.has(r)) {
      throw new Error(`${where}.regions lists '${r}' twice.`);
    }
    seen.add(r);
  }
  const u = cfg.usEast1 ?? {};
  if (typeof u !== 'object' || u === null || Array.isArray(u)) {
    throw new Error(`${where}.usEast1 must be an object, e.g. { lambdaEdge: true }.`);
  }
  for (const [key, value] of Object.entries(u)) {
    if (key !== 'acm' && key !== 'waf' && key !== 'lambdaEdge') {
      throw new Error(`${where}.usEast1: unknown setting '${key}'. It takes acm, waf and lambdaEdge.`);
    }
    if (value !== undefined && typeof value !== 'boolean') {
      throw new Error(`${where}.usEast1.${key} must be true or false.`);
    }
  }
  return { regions: [...cfg.regions], acm: u.acm ?? true, waf: u.waf ?? true, lambdaEdge: u.lambdaEdge ?? false };
}

/** The SCP statements for a checked plan. */
export function allowedRegionsStatements(p: AllowedRegionsPlan): Record<string, unknown>[] {
  // us-east-1 needs its own, narrower statement unless it's simply allowed.
  const usEast1Open = !p.regions.includes(usEast1) && (p.acm || p.waf || p.lambdaEdge);
  const lambdaEdge = p.lambdaEdge && usEast1Open;
  const notIn = { StringNotEquals: { 'aws:RequestedRegion': usEast1Open ? [...p.regions, usEast1] : p.regions } };
  const inUsEast1 = { StringEquals: { 'aws:RequestedRegion': usEast1 } };

  const statements: Record<string, unknown>[] = [
    {
      Sid: 'DenyOutsideAllowedRegions',
      Effect: 'Deny',
      NotAction: p.lambdaEdge ? [...globalServiceActions, ...edgeLogActions] : globalServiceActions,
      Resource: '*',
      Condition: notIn,
    },
  ];
  if (p.lambdaEdge) {
    // Execution logs, in whichever region the function ran: their log groups only.
    statements.push({
      Sid: 'OutsideRegionsOnlyEdgeLogs',
      Effect: 'Deny',
      Action: edgeLogActions,
      NotResource: edgeLogGroups,
      Condition: notIn,
    });
  }
  if (!usEast1Open) return statements;

  const logs = [...(p.waf ? wafLogActions : []), ...(lambdaEdge ? edgeLogActions : [])];
  statements.push({
    Sid: 'UsEast1OnlyAnvilNeeds',
    Effect: 'Deny',
    NotAction: [
      ...globalServiceActions,
      ...(p.acm ? ['acm:*'] : []),
      ...(p.waf ? ['wafv2:*'] : []),
      ...(lambdaEdge ? ['lambda:*'] : []),
      ...[...new Set(logs)],
    ],
    Resource: '*',
    Condition: inUsEast1,
  });
  if (logs.length > 0) {
    const groups = [...(p.waf ? [wafLogGroups] : []), ...(lambdaEdge ? [edgeLogGroups] : [])];
    statements.push({
      Sid: 'UsEast1OnlyExemptLogGroups',
      Effect: 'Deny',
      Action: logGroupWriteActions,
      NotResource: groups.length === 1 ? groups[0] : groups,
      Condition: inUsEast1,
    });
  }
  if (lambdaEdge) {
    // An SCP can't tell an edge function from a normal one, so us-east-1
    // Lambda is held to what Lambda@Edge uses. CloudFront's invocations
    // aren't by an IAM principal, so the invoke deny doesn't touch them.
    statements.push(
      { Sid: 'UsEast1LambdaEdgeOnly', Effect: 'Deny', Action: nonEdgeLambdaActions, Resource: '*', Condition: inUsEast1 },
      {
        Sid: 'UsEast1LambdaNoVpc',
        Effect: 'Deny',
        Action: ['lambda:CreateFunction', 'lambda:UpdateFunctionConfiguration'],
        Resource: '*',
        Condition: { ...inUsEast1, Null: { 'lambda:VpcIds': 'false' } },
      },
      {
        Sid: 'UsEast1LambdaNoLayers',
        Effect: 'Deny',
        Action: ['lambda:CreateFunction', 'lambda:UpdateFunctionConfiguration'],
        Resource: '*',
        Condition: { ...inUsEast1, Null: { 'lambda:Layer': 'false' } },
      }
    );
  }
  return statements;
}

/** Preview lines: what's allowed, what's exempt, and what that means. */
export function allowedRegionsPreview(p: AllowedRegionsPlan): [string, string][] {
  const lines: [string, string][] = [
    ['allow', p.regions.join(', ')],
    ['exempt', 'global services (iam, organizations, sts, sso, signin, route53, cloudfront, support, billing, …)'],
    ['', 'console reads (cloudwatch and logs reads), kms, config, access-analyzer, servicequotas, cloudshell'],
  ];
  if (p.regions.includes(usEast1)) {
    lines.push(['us-east-1', 'allowed (in regions): acm, waf and Lambda@Edge need no exemption']);
  } else {
    const on = [...(p.acm ? ['acm'] : []), ...(p.waf ? ['waf (aws-waf-logs-* log groups only)'] : [])];
    lines.push(['us-east-1', on.length > 0 ? on.join(', ') : 'nothing beyond global services (acm and waf off)']);
    lines.push([
      '',
      p.lambdaEdge
        ? 'lambdaEdge on (usEast1.lambdaEdge: true), edge-shaped only: no invoke, URLs, triggers, permissions, VPC or layers'
        : 'lambdaEdge off: SvelteKitSite edge-oac sites fail to deploy (use oac, or set usEast1.lambdaEdge)',
    ]);
  }
  if (p.lambdaEdge) {
    lines.push(['logs', '/aws/lambda/us-east-1.* in every region (Lambda@Edge execution logs)']);
    lines.push(['note', 'Lambda@Edge runs at CloudFront locations worldwide: request data is processed outside these regions']);
  }
  if (p.waf && !p.regions.includes(usEast1)) {
    lines.push(['note', 'CloudFront WAF logs (client IPs, URIs, headers) are stored in us-east-1; for data residency set usEast1.waf: false or keep WAF logging off']);
  }
  lines.push(['note', 'region SCPs intersect: a region must be allowed by every one that applies, so replace a hand-made region SCP rather than keeping both']);
  return lines;
}

/**
 * Opt-in: deny every request outside `regions`, at Root, in its own policy
 * (anvil-allowed-regions) so it can replace a hand-made region SCP one for
 * one. Global services are always exempt; ACM and WAF stay allowed in
 * us-east-1 unless turned off, Lambda@Edge only if turned on. No principal is
 * exempt, anvil-org-automation included (06-guardrails.md, Anvil's exemption).
 */
export function allowedRegions(cfg: AllowedRegionsConfig): Rule {
  const p = planAllowedRegions(cfg);
  return {
    name: 'allowedRegions',
    target: 'root',
    policy: 'anvil-allowed-regions',
    blocks: `requests outside ${p.regions.join(', ')} (global services exempt)`,
    statements: () => allowedRegionsStatements(p),
    preview: allowedRegionsPreview(p),
  };
}
