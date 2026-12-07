// Guardrail tests: node's built-in runner, no AWS calls. Not part of the SDK
// build (tsconfig lists its files). Run from sdk/nodejs:
//   npx tsc --outDir /tmp/anvil-org-test --module commonjs --target ES2020 --strict \
//     --esModuleInterop --skipLibCheck org/guardrails/guardrails.test.ts \
//   && node --test /tmp/anvil-org-test/guardrails/guardrails.test.js
import { test } from 'node:test';
import * as assert from 'node:assert/strict';
import { planGuardrails, optInRules } from './plan';
import { policyDocument, maxScpSize } from './policy';
import { allowedRegions, allowedRegionsStatements, planAllowedRegions, globalServiceActions } from './rules/allowedRegions';
import { AllowedRegionsConfig } from './config';
import { PlannedOu } from '../ous/plan';
import { PlannedAccount } from '../accounts/plan';

type Statement = Record<string, any>;

function doc(cfg: AllowedRegionsConfig): { Version: string; Statement: Statement[] } {
  return JSON.parse(policyDocument('anvil-allowed-regions', [allowedRegions(cfg)], {}));
}

function sid(d: { Statement: Statement[] }, name: string): Statement | undefined {
  return d.Statement.find((s) => s.Sid === name);
}

/** The SCP grammar AWS checks: unique alphanumeric Sids, Deny only, one of Action/NotAction and of Resource/NotResource. */
function assertValidScp(d: { Version: string; Statement: Statement[] }): void {
  assert.equal(d.Version, '2012-10-17');
  const sids = new Set<string>();
  for (const s of d.Statement) {
    assert.match(s.Sid, /^[A-Za-z0-9]+$/);
    assert.ok(!sids.has(s.Sid), `duplicate Sid ${s.Sid}`);
    sids.add(s.Sid);
    assert.equal(s.Effect, 'Deny');
    assert.ok(('Action' in s) !== ('NotAction' in s), `${s.Sid}: exactly one of Action, NotAction`);
    assert.ok(('Resource' in s) !== ('NotResource' in s), `${s.Sid}: exactly one of Resource, NotResource`);
    for (const key of ['Action', 'NotAction']) {
      const list: string[] = [s[key] ?? []].flat();
      assert.equal(new Set(list).size, list.length, `${s.Sid}: duplicate in ${key}`);
      for (const a of list) assert.match(a, /^[a-z0-9-]+:[A-Za-z*]+$/, `${s.Sid}: bad action ${a}`);
    }
    assert.ok(s.Condition && Object.keys(s.Condition).length > 0, `${s.Sid}: every region deny is conditional`);
  }
  assert.ok(JSON.stringify(d).length <= maxScpSize);
}

test('design example 1: default (global services + acm + waf)', () => {
  const d = doc({ regions: ['ap-southeast-2'] });
  assertValidScp(d);
  const outside = sid(d, 'DenyOutsideAllowedRegions')!;
  assert.deepEqual(outside.NotAction, globalServiceActions);
  assert.deepEqual(outside.Condition, { StringNotEquals: { 'aws:RequestedRegion': ['ap-southeast-2', 'us-east-1'] } });
  const usEast1 = sid(d, 'UsEast1OnlyAnvilNeeds')!;
  assert.deepEqual(usEast1.Condition, { StringEquals: { 'aws:RequestedRegion': 'us-east-1' } });
  assert.ok(usEast1.NotAction.includes('acm:*'));
  assert.ok(usEast1.NotAction.includes('wafv2:*'));
  assert.ok(!usEast1.NotAction.includes('lambda:*'));
  assert.equal(sid(d, 'UsEast1OnlyExemptLogGroups')!.NotResource, 'arn:aws:logs:*:*:log-group:aws-waf-logs-*');
  assert.equal(sid(d, 'OutsideRegionsOnlyEdgeLogs'), undefined);
  assert.equal(sid(d, 'UsEast1LambdaEdgeOnly'), undefined);
});

test('design example 2: lambdaEdge on', () => {
  const d = doc({ regions: ['ap-southeast-2'], usEast1: { lambdaEdge: true } });
  assertValidScp(d);
  const outside = sid(d, 'DenyOutsideAllowedRegions')!;
  for (const a of ['logs:CreateLogGroup', 'logs:CreateLogStream', 'logs:PutLogEvents']) {
    assert.ok(outside.NotAction.includes(a));
  }
  // ...but only on Lambda@Edge's log groups.
  const edgeLogs = sid(d, 'OutsideRegionsOnlyEdgeLogs')!;
  assert.equal(edgeLogs.NotResource, 'arn:aws:logs:*:*:log-group:/aws/lambda/us-east-1.*');
  assert.deepEqual(edgeLogs.Condition, outside.Condition);
  assert.ok(sid(d, 'UsEast1OnlyAnvilNeeds')!.NotAction.includes('lambda:*'));
  assert.deepEqual(sid(d, 'UsEast1OnlyExemptLogGroups')!.NotResource, [
    'arn:aws:logs:*:*:log-group:aws-waf-logs-*',
    'arn:aws:logs:*:*:log-group:/aws/lambda/us-east-1.*',
  ]);
  // Edge-shaped: nothing but CloudFront can run a us-east-1 function.
  const edgeOnly = sid(d, 'UsEast1LambdaEdgeOnly')!;
  for (const a of ['lambda:InvokeFunction', 'lambda:AddPermission', 'lambda:CreateEventSourceMapping', 'lambda:CreateFunctionUrlConfig']) {
    assert.ok(edgeOnly.Action.includes(a));
  }
  assert.ok(!edgeOnly.Action.includes('lambda:GetFunction'));
  assert.ok(!edgeOnly.Action.some((a: string) => a.startsWith('lambda:EnableReplication')));
  assert.deepEqual(sid(d, 'UsEast1LambdaNoVpc')!.Condition.Null, { 'lambda:VpcIds': 'false' });
  assert.deepEqual(sid(d, 'UsEast1LambdaNoLayers')!.Condition.Null, { 'lambda:Layer': 'false' });
});

test('design example 3: no CloudFront at all (acm and waf off)', () => {
  const d = doc({ regions: ['ap-southeast-2'], usEast1: { acm: false, waf: false } });
  assertValidScp(d);
  // us-east-1 is just another denied region.
  assert.equal(d.Statement.length, 1);
  assert.deepEqual(sid(d, 'DenyOutsideAllowedRegions')!.Condition, {
    StringNotEquals: { 'aws:RequestedRegion': ['ap-southeast-2'] },
  });
});

test('us-east-1 in regions: no us-east-1 statements, no edge-shaped denies', () => {
  const d = doc({ regions: ['us-east-1', 'ap-southeast-2'], usEast1: { lambdaEdge: true } });
  assertValidScp(d);
  assert.deepEqual(
    d.Statement.map((s) => s.Sid),
    ['DenyOutsideAllowedRegions', 'OutsideRegionsOnlyEdgeLogs']
  );
});

test('the global exemptions: console needs in, regional data services and log writes out', () => {
  for (const a of ['wafv2:*', 'waf-regional:*', 'acm:*', 'lambda:*', 'logs:*', 's3:*', 'ec2:*', 'cloudwatch:*', 'dynamodb:*']) {
    assert.ok(!globalServiceActions.includes(a), a);
  }
  for (const a of [
    'iam:*', 'organizations:*', 'sts:*', 'route53:*', 'cloudfront:*', 'support:*',
    'cloudwatch:BatchGet*', 'cloudwatch:Describe*', 'cloudwatch:Get*', 'cloudwatch:List*', 'cloudwatch:GenerateQuery',
    'kms:*', 'config:*', 'access-analyzer:*', 'servicequotas:*', 'tag:GetResources', 'cloudshell:*',
    'signin:*', 'sso:*', 'sso-oauth:*', 'sso-directory:*', 'identitystore:*', 'identitystore-auth:*',
    'logs:Describe*', 'logs:Get*', 'logs:List*', 'logs:FilterLogEvents', 'logs:StartQuery', 'logs:StopQuery',
    'logs:StartLiveTail', 'logs:StopLiveTail',
  ]) {
    assert.ok(globalServiceActions.includes(a), a);
  }
  // Every log action exempted everywhere is a read.
  for (const a of globalServiceActions.filter((a) => a.startsWith('logs:'))) {
    assert.match(a, /^logs:(Describe|Get|List|FilterLogEvents|Start|Stop)/, a);
    assert.doesNotMatch(a, /Create|Put|Delete|Tag|Associate/, a);
  }
});

/** IAM action matching: case-insensitive, * matches anything. */
function matches(pattern: string, action: string): boolean {
  const re = new RegExp('^' + pattern.split('*').map((p) => p.replace(/[.+?^${}()|[\]\\]/g, '\\$&')).join('.*') + '$', 'i');
  return re.test(action);
}

test('log reads in us-east-1 are not caught by the log-group write deny; writes still are', () => {
  for (const cfg of [{ regions: ['ap-southeast-2'] }, { regions: ['ap-southeast-2'], usEast1: { lambdaEdge: true } }]) {
    const d = doc(cfg);
    const writes = sid(d, 'UsEast1OnlyExemptLogGroups')!;
    const reads = [
      'logs:DescribeLogGroups', 'logs:DescribeLogStreams', 'logs:GetLogEvents', 'logs:GetQueryResults',
      'logs:ListTagsLogGroup', 'logs:ListTagsForResource', 'logs:FilterLogEvents', 'logs:StartQuery',
      'logs:StopQuery', 'logs:StartLiveTail', 'logs:StopLiveTail',
    ];
    for (const a of reads) {
      assert.ok(!writes.Action.some((p: string) => matches(p, a)), `${a} caught by the write deny`);
      assert.ok(sid(d, 'UsEast1OnlyAnvilNeeds')!.NotAction.some((p: string) => matches(p, a)), `${a} not exempt in us-east-1`);
      assert.ok(sid(d, 'DenyOutsideAllowedRegions')!.NotAction.some((p: string) => matches(p, a)), `${a} not exempt elsewhere`);
    }
    // Residency: storing logs in us-east-1 outside the exempt log groups stays denied.
    for (const a of ['logs:CreateLogGroup', 'logs:CreateLogStream', 'logs:PutLogEvents', 'logs:PutRetentionPolicy', 'logs:TagResource']) {
      assert.ok(writes.Action.some((p: string) => matches(p, a)), `${a} not limited to exempt log groups`);
    }
    assert.equal([writes.NotResource].flat()[0], 'arn:aws:logs:*:*:log-group:aws-waf-logs-*');
    // ...and outside the regions (not us-east-1), log writes aren't exempt at all without lambdaEdge.
    const outside = sid(d, 'DenyOutsideAllowedRegions')!.NotAction;
    if (!cfg.usEast1) {
      for (const a of ['logs:CreateLogGroup', 'logs:PutLogEvents']) {
        assert.ok(!outside.some((p: string) => matches(p, a)), `${a} exempt outside regions`);
      }
    }
  }
});

test('preview lines follow the design', () => {
  const lines = allowedRegions({ regions: ['ap-southeast-2'], usEast1: { lambdaEdge: true } }).preview!;
  const text = lines.map(([l, t]) => `${l} ${t}`).join('\n');
  assert.match(text, /^allow ap-southeast-2$/m);
  assert.match(text, /^exempt global services \(iam, organizations, sts, sso, signin, route53, cloudfront, support/m);
  assert.match(text, /console reads \(cloudwatch and logs reads\), kms, config/);
  assert.match(text, /^us-east-1 acm, waf \(aws-waf-logs-\* log groups only\)$/m);
  assert.match(text, /lambdaEdge on \(usEast1\.lambdaEdge: true\), edge-shaped only/);
  assert.match(text, /^logs \/aws\/lambda\/us-east-1\.\* in every region/m);
  assert.match(text, /replace a hand-made region SCP/);
  const off = allowedRegions({ regions: ['ap-southeast-2'] }).preview!.map(([, t]) => t).join('\n');
  assert.match(off, /lambdaEdge off: SvelteKitSite edge-oac sites fail to deploy/);
});

test('config errors say what to fix', () => {
  const bad: [unknown, RegExp][] = [
    [{ regions: [] }, /at least one region/],
    [{}, /at least one region/],
    [{ regions: ['ap-southeast'] }, /'ap-southeast' isn't a region name/],
    [{ regions: ['Sydney'] }, /isn't a region name/],
    [{ regions: ['eu-west-1', 'eu-west-1'] }, /twice/],
    [{ regions: ['eu-west-1'], region: 'x' }, /unknown setting 'region'/],
    [{ regions: ['eu-west-1'], usEast1: { cloudfront: true } }, /unknown setting 'cloudfront'/],
    [{ regions: ['eu-west-1'], usEast1: { waf: 'no' } }, /must be true or false/],
  ];
  for (const [cfg, msg] of bad) {
    assert.throws(() => planAllowedRegions(cfg as AllowedRegionsConfig), msg);
  }
  assert.throws(() => optInRules({ allowRegions: {} } as any), /unknown rule 'allowRegions'/);
  assert.deepEqual(planAllowedRegions({ regions: ['us-gov-west-1'] }).regions, ['us-gov-west-1']);
});

test('planGuardrails puts allowedRegions in its own policy at Root', () => {
  const ous = [{ path: 'Suspended' }] as PlannedOu[];
  const accounts = [] as PlannedAccount[];
  const without = planGuardrails(ous, accounts);
  assert.deepEqual(without.map((p) => p.name), ['anvil-baseline', 'anvil-suspended']);
  const planned = planGuardrails(ous, accounts, { allowedRegions: { regions: ['ap-southeast-2'] } });
  assert.deepEqual(planned.map((p) => [p.name, p.target]), [
    ['anvil-baseline', 'root'],
    ['anvil-allowed-regions', 'root'],
    ['anvil-suspended', 'suspended'],
  ]);
  // The baseline policy doesn't change when allowedRegions is turned on.
  assert.deepEqual(planned[0].rules.map((r) => r.name), without[0].rules.map((r) => r.name));
});

test('size: every region and every exemption fits, and oversize fails at plan time', () => {
  const every = [
    'us-east-2', 'us-west-1', 'us-west-2', 'af-south-1', 'ap-east-1', 'ap-south-1', 'ap-south-2',
    'ap-southeast-1', 'ap-southeast-2', 'ap-southeast-3', 'ap-southeast-4', 'ap-southeast-5', 'ap-southeast-7',
    'ap-northeast-1', 'ap-northeast-2', 'ap-northeast-3', 'ca-central-1', 'ca-west-1', 'eu-central-1',
    'eu-central-2', 'eu-west-1', 'eu-west-2', 'eu-west-3', 'eu-south-1', 'eu-south-2', 'eu-north-1',
    'il-central-1', 'me-south-1', 'me-central-1', 'mx-central-1', 'sa-east-1',
  ];
  const size = policyDocument('anvil-allowed-regions', [allowedRegions({ regions: every, usEast1: { lambdaEdge: true } })], {}).length;
  assert.ok(size <= maxScpSize, `${size} characters`);
  // Realistic configs (a few regions, every exemption) also fit the pre-2026 limit of 5,120.
  for (const regions of [['ap-southeast-2', 'ap-northeast-1'], ['ap-southeast-2', 'ap-southeast-4', 'ap-northeast-1', 'eu-west-1']]) {
    const s = policyDocument('anvil-allowed-regions', [allowedRegions({ regions, usEast1: { lambdaEdge: true } })], {}).length;
    assert.ok(s <= 5120, `${regions.join(', ')}: ${s} characters`);
  }
  const huge = { ...allowedRegions({ regions: ['eu-west-1'] }), statements: () => allowedRegionsStatements({ regions: Array(900).fill('eu-west-1'), acm: true, waf: true, lambdaEdge: false }) };
  assert.throws(() => policyDocument('anvil-allowed-regions', [huge], {}), /SCP anvil-allowed-regions \(allowedRegions\) is \d+ characters; AWS allows 10240\. Shorten its config/);
});
