// Config for `guardrails` in new Org({...}): opt-in rules and their
// parameters. Config only makes guardrails stricter; the baseline is always
// on. Design: contributing/design/org/06-guardrails.md.

/** us-east-1 exemptions Anvil features need, whatever the org's regions. */
export interface AllowedRegionsUsEast1 {
  /**
   * ACM certificates in us-east-1, for custom domains on CloudFront sites,
   * edge API Gateway and the Cognito hosted UI. Certificates hold no data.
   * Default: true.
   */
  acm?: boolean;
  /**
   * WAFv2 in us-east-1, plus log groups named `aws-waf-logs-*` there, for
   * `Waf` with CloudFront scope. **WAF logs hold client IPs, URIs and
   * headers** and CloudFront-scope WAF logs must live in us-east-1: an org
   * that set `allowedRegions` for data residency should set this to false or
   * keep WAF logging off. Default: true.
   */
  waf?: boolean;
  /**
   * Lambda@Edge, for SvelteKitSite `edge-oac`: Lambda in us-east-1 (limited
   * to what an edge function needs: it can only be run by CloudFront, with
   * no VPC, layers, URLs, triggers or permissions), plus Lambda@Edge's
   * execution log groups (`/aws/lambda/us-east-1.*`) in every region.
   *
   * Off by default: Lambda@Edge runs at CloudFront locations worldwide by
   * design, and no SCP can stop that, so request data is processed outside
   * `regions`. Turn it on only if edge processing is acceptable; otherwise
   * use `oac` sites. Default: false.
   */
  lambdaEdge?: boolean;
}

/** Deny every request outside a list of regions, at Root. */
export interface AllowedRegionsConfig {
  /** The regions accounts may use, e.g. ['ap-southeast-2']. At least one. */
  regions: string[];
  /**
   * What stays allowed in us-east-1 for Anvil features when us-east-1 isn't
   * in `regions`. Global services (IAM, Organizations, STS, Route 53,
   * CloudFront, Support, billing, …) are always exempt and can't be turned off.
   */
  usEast1?: AllowedRegionsUsEast1;
}

/** Opt-in guardrails. Each makes the org stricter. */
export interface OrgGuardrails {
  /**
   * Deny every request outside `regions`, on Root (every member account; SCPs
   * never apply to the management account). Global services are always
   * exempt; ACM and WAF stay allowed in us-east-1 unless turned off, and
   * Lambda@Edge only if turned on.
   *
   * Region SCPs intersect: a region must be allowed by every one that
   * applies. Replace a hand-made region SCP rather than keeping both.
   *
   * @example
   * // global services + acm + waf. edge-oac sites fail to deploy.
   * allowedRegions: { regions: ['ap-southeast-2'] },
   * // opt in to Lambda@Edge for edge-oac sites
   * allowedRegions: { regions: ['ap-southeast-2'], usEast1: { lambdaEdge: true } },
   * // no CloudFront at all
   * allowedRegions: { regions: ['ap-southeast-2'], usEast1: { acm: false, waf: false } },
   */
  allowedRegions?: AllowedRegionsConfig;
}
