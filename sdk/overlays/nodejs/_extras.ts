// Hand-written exports merged into the generated index.ts barrel.
//
// gen-sdk regenerates index.ts on every build with no knowledge of the
// hand-written modules in this overlay. fix-sdk.ts appends a single
// `export * from "./_extras";` to the generated index — everything those
// extra exports resolve to lives here, as real code (not strings in a script).
import * as pulumi from "@pulumi/pulumi";

// Hand-written App class.
export {
  App,
  AppConfig,
  Context,
  AwsProviderConfig,
  GcpProviderConfig,
  DefaultsConfig,
  StateConfig,
  ComplianceConfig,
  ComplianceFramework,
  ComplianceSchedule,
  ComplianceRetention,
} from "./app";

// Hand-written Org class (AWS Organizations).
export {
  Org,
  OrgConfig,
  OrgOus,
  OrgOuConfig,
  OrgDefaultsConfig,
  OrgAccounts,
  OrgAccountConfig,
  OrgAccountImport,
  PlannedOu,
  planOrgOus,
  PlannedAccount,
  planOrgAccounts,
  PlannedPolicy,
  planGuardrails,
} from "./org";

// App-wide security group defaults
export { VpcDefaultsConfig } from "./vpc_defaults";

// Hand-written Block class
export { Block, BlockArgs } from "./block";

// Grant helpers
export * from "./grants";

// Adds vpc.network to the generated Vpc class. The bare import runs the file:
// a type-only export alone is dropped from the compiled JS.
import "./vpc_network";
export { VpcNetwork } from "./vpc_network";

// Re-exported Pulumi primitives
// Users can import anvil.Output, anvil.ComponentResource, etc. without @pulumi/pulumi
export {
  ComponentResource,
  ComponentResourceOptions,
  CustomResource,
  ResourceOptions,
  ProviderResource,
  Config,
  output,
  all,
  secret,
  interpolate,
  concat,
  getProject,
  getStack,
} from "@pulumi/pulumi";
export type { Output, Input, Inputs } from "@pulumi/pulumi";

// Escape hatch — full Pulumi namespace for anything not re-exported
export { pulumi };
