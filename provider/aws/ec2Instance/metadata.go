package ec2instance

import (
	"fmt"

	"github.com/pulumi/pulumi/sdk/v3/go/pulumi"
)

// Ec2InstanceImdsV1Args records why IMDSv1 is turned back on through the
// hatch. Without it, a hatch override that re-enables IMDSv1 fails preview.
type Ec2InstanceImdsV1Args struct {
	// Justification says why IMDSv1 is needed, e.g. "vendor agent v3 only
	// supports IMDSv1; removal tracked in OPS-412". Shown in preview and
	// written to the instance's anvil:imdsv1-justification tag.
	Justification string `pulumi:"justification"`
}

const imdsV1Tag = "anvil:imdsv1-justification"

// metadataOptions are IMDSv2 only with a hop limit of 1, so containers on
// the box can't reach the credentials and SSRF can't use IMDSv1 (Security
// Hub EC2.8).
func metadataOptions() pulumi.Map {
	return pulumi.Map{
		"httpEndpoint":            pulumi.String("enabled"),
		"httpTokens":              pulumi.String("required"),
		"httpPutResponseHopLimit": pulumi.Int(1),
		"instanceMetadataTags":    pulumi.String("disabled"),
	}
}

// weakensImds reports whether a hatch override undoes the IMDS defaults:
// IMDSv1 back on, or a hop limit that lets containers reach credentials.
func weakensImds(hatch map[string]interface{}) (bool, string) {
	meta, ok := hatch["metadataOptions"].(map[string]interface{})
	if !ok {
		return false, ""
	}
	if tokens, ok := meta["httpTokens"].(string); ok && tokens != "required" {
		return true, fmt.Sprintf("metadataOptions.httpTokens: %q re-enables IMDSv1", tokens)
	}
	if hop, ok := toInt(meta["httpPutResponseHopLimit"]); ok && hop > 1 {
		return true, fmt.Sprintf("metadataOptions.httpPutResponseHopLimit: %d lets containers on the box reach its credentials", hop)
	}
	return false, ""
}

// checkImds fails preview when the hatch weakens IMDS without a written
// justification, and warns when it has one.
func checkImds(ctx *pulumi.Context, name string, args Ec2InstanceArgs, parent pulumi.Resource) error {
	weak, what := weakensImds(args.Hatch["ec2Instance"])
	if !weak {
		if args.ImdsV1 != nil {
			return fmt.Errorf("ec2 instance %q: imdsV1 is set, but the hatch doesn't change metadataOptions. Remove imdsV1", name)
		}
		return nil
	}
	if args.ImdsV1 == nil || args.ImdsV1.Justification == "" {
		return fmt.Errorf("ec2 instance %q: hatch.ec2Instance.%s. That lets SSRF steal the instance's credentials (Security Hub EC2.8). "+
			"If it is really needed, say why in imdsV1: { justification: '...' }", name, what)
	}
	if parent != nil {
		warn(ctx, parent, fmt.Sprintf("%s: %s (justification: %s). Credentials can be stolen through SSRF (Security Hub EC2.8).",
			name, what, args.ImdsV1.Justification))
	}
	return nil
}

// tagValue fits a string into an AWS tag value (256 characters).
func tagValue(s string) string {
	if len(s) > 256 {
		return s[:253] + "..."
	}
	return s
}

func toInt(v interface{}) (int, bool) {
	switch n := v.(type) {
	case int:
		return n, true
	case float64:
		return int(n), true
	case int64:
		return int(n), true
	}
	return 0, false
}
