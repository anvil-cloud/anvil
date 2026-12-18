package ec2instance

import (
	"encoding/json"
	"fmt"
	"strings"

	provider "github.com/anvil-cloud/anvil/provider/internal/shared"
	"github.com/pulumi/pulumi-aws/sdk/v7/go/aws/iam"
	"github.com/pulumi/pulumi-aws/sdk/v7/go/aws/ssm"
	"github.com/pulumi/pulumi/sdk/v3/go/pulumi"
)

// Ec2InstancePatchingArgs opts the instance into patching. Without it,
// patching is yours, and preview warns when the instance is behind the
// latest Amazon Linux 2023.
type Ec2InstancePatchingArgs struct {
	// Method is how the instance is patched:
	//   "scan"    report only: Patch Manager's scan plus an AL2023 release
	//             check, recorded as compliance. Installs nothing.
	//   "inPlace" dnf upgrade --releasever=latest, reboot if needed, then the
	//             same scan, so compliance is recorded (Security Hub SSM.2).
	//   "replace" follow the newest AL2023 image: the next deploy after a
	//             release replaces the instance. Root volume contents are lost;
	//             keep data on storage.data. No schedule.
	Method string `pulumi:"method"`

	// Schedule is when scan and inPlace run. Required for them.
	Schedule *Ec2InstanceScheduleArgs `pulumi:"schedule,optional"`

	// Reboot is "ifNeeded" (reboot when AL2023 leaves its reboot hint, e.g.
	// after a kernel update) or "never" (leave the hint for you). inPlace
	// only. Default: "ifNeeded".
	Reboot string `pulumi:"reboot,optional"`
}

const (
	patchScan    = "scan"
	patchInPlace = "inPlace"
	patchReplace = "replace"
)

func validatePatching(name string, args Ec2InstanceArgs) error {
	p := args.Patching
	if p == nil {
		return nil
	}
	switch p.Method {
	case patchScan, patchInPlace:
		if p.Schedule == nil {
			return fmt.Errorf("ec2 instance %q: patching.method %q needs a schedule, e.g. { cron: '0 3 ? * SUN *', timezone: 'Australia/Sydney' }", name, p.Method)
		}
		if err := validateSchedule(name, "patching.schedule", *p.Schedule); err != nil {
			return err
		}
		if !ssmEnabled(args) {
			return fmt.Errorf("ec2 instance %q: patching.method %q runs through Systems Manager; set ssm: { enabled: true }", name, p.Method)
		}
	case patchReplace:
		if p.Schedule != nil {
			return fmt.Errorf("ec2 instance %q: patching.method \"replace\" happens at deploy, when a new image exists; remove patching.schedule", name)
		}
		if args.Ami != nil {
			return fmt.Errorf("ec2 instance %q: patching.method \"replace\" follows the latest AL2023 image; remove ami", name)
		}
	default:
		return fmt.Errorf("ec2 instance %q: patching.method must be \"scan\", \"inPlace\" or \"replace\", got %q", name, p.Method)
	}
	switch p.Reboot {
	case "", "ifNeeded", "never":
	default:
		return fmt.Errorf("ec2 instance %q: patching.reboot must be \"ifNeeded\" or \"never\", got %q", name, p.Reboot)
	}
	if p.Reboot != "" && p.Method != patchInPlace {
		return fmt.Errorf("ec2 instance %q: patching.reboot only applies to method \"inPlace\"", name)
	}
	return nil
}

// warnReplaceLosesRoot is shown on every deploy that would replace the
// instance for a new image without a data volume.
func warnReplaceLosesRoot(ctx *pulumi.Context, name string, args Ec2InstanceArgs, existing *existingInstance, img image, parent pulumi.Resource) {
	if !img.followLatest || existing == nil || existing.ami == img.latest {
		return
	}
	msg := fmt.Sprintf("%s: replaced for the new AL2023 image %s (patching: replace).", name, img.latest)
	if args.Storage == nil || args.Storage.Data == nil {
		msg += " Root volume contents are lost (no storage.data)."
	} else {
		msg += " The data volume is detached and reattached to the new instance."
	}
	warn(ctx, parent, msg)
}

// patchTarget says which boxes a maintenance window runs on.
type patchTarget struct {
	key    string
	values pulumi.StringArrayInput
}

func instanceTarget(id pulumi.StringInput) patchTarget {
	return patchTarget{key: "InstanceIds", values: pulumi.StringArray{id}}
}

func groupTarget(groupName pulumi.StringInput) patchTarget {
	return patchTarget{key: "tag:aws:autoscaling:groupName", values: pulumi.StringArray{groupName}}
}

// createPatching sets up scan and inPlace: an SSM document with the steps, a
// maintenance window on the schedule (maintenance windows take a timezone;
// State Manager associations don't), and the instance's permissions.
func createPatching(ctx *pulumi.Context, name, stage, stageId string, p *Ec2InstancePatchingArgs, target patchTarget, role *iam.Role, parent pulumi.Resource) (pulumi.Resource, error) {
	if p == nil || p.Method == patchReplace {
		return nil, nil
	}
	policy, err := iam.NewRolePolicy(ctx, name+"-patching", &iam.RolePolicyArgs{
		Role:   role.Name,
		Policy: pulumi.String(patchingPolicy),
	}, pulumi.Parent(parent))
	if err != nil {
		return nil, fmt.Errorf("failed to create patching policy for %q: %w", name, err)
	}

	content, err := patchDocument(p)
	if err != nil {
		return nil, err
	}
	doc, err := ssm.NewDocument(ctx, name+"-patch-doc", &ssm.DocumentArgs{
		Name:           pulumi.String(provider.PhysicalName(stage, name, "patch", stageId)),
		DocumentType:   pulumi.String("Command"),
		DocumentFormat: pulumi.String("JSON"),
		Content:        pulumi.String(content),
		Tags:           pulumi.StringMap{"ManagedBy": pulumi.String("anvil")},
	}, pulumi.Parent(parent))
	if err != nil {
		return nil, fmt.Errorf("failed to create patching document for %q: %w", name, err)
	}

	window, err := ssm.NewMaintenanceWindow(ctx, name+"-patch-window", &ssm.MaintenanceWindowArgs{
		Name:                     pulumi.String(provider.PhysicalName(stage, name, "patch-window", stageId)),
		Schedule:                 pulumi.String(awsCron(*p.Schedule)),
		ScheduleTimezone:         pulumi.String(timezoneOrUTC(*p.Schedule)),
		Duration:                 pulumi.Int(3),
		Cutoff:                   pulumi.Int(1),
		AllowUnassociatedTargets: pulumi.Bool(false),
		Tags:                     pulumi.StringMap{"ManagedBy": pulumi.String("anvil")},
	}, pulumi.Parent(parent))
	if err != nil {
		return nil, fmt.Errorf("failed to create maintenance window for %q: %w", name, err)
	}
	windowTarget, err := ssm.NewMaintenanceWindowTarget(ctx, name+"-patch-target", &ssm.MaintenanceWindowTargetArgs{
		WindowId:     window.ID(),
		ResourceType: pulumi.String("INSTANCE"),
		Targets: ssm.MaintenanceWindowTargetTargetArray{&ssm.MaintenanceWindowTargetTargetArgs{
			Key:    pulumi.String(target.key),
			Values: target.values,
		}},
	}, pulumi.Parent(parent))
	if err != nil {
		return nil, fmt.Errorf("failed to create maintenance window target for %q: %w", name, err)
	}
	if _, err := ssm.NewMaintenanceWindowTask(ctx, name+"-patch-task", &ssm.MaintenanceWindowTaskArgs{
		WindowId: window.ID(),
		TaskType: pulumi.String("RUN_COMMAND"),
		TaskArn:  doc.Name,
		Targets: ssm.MaintenanceWindowTaskTargetArray{&ssm.MaintenanceWindowTaskTargetArgs{
			Key:    pulumi.String("WindowTargetIds"),
			Values: pulumi.StringArray{windowTarget.ID()},
		}},
		// One box at a time, so a group never patches every box at once.
		MaxConcurrency: pulumi.String("1"),
		MaxErrors:      pulumi.String("1"),
		TaskInvocationParameters: &ssm.MaintenanceWindowTaskTaskInvocationParametersArgs{
			RunCommandParameters: &ssm.MaintenanceWindowTaskTaskInvocationParametersRunCommandParametersArgs{
				TimeoutSeconds: pulumi.Int(3600),
			},
		},
	}, pulumi.Parent(parent)); err != nil {
		return nil, fmt.Errorf("failed to create maintenance window task for %q: %w", name, err)
	}
	return policy, nil
}

// patchingPolicy is what the SSM agent needs to run Patch Manager's scan and
// record compliance. Patch Manager's own S3 buckets are AWS-owned and read
// only; the Put* actions only write this instance's own records. AWS only
// accepts Resource "*" for them. No ssm:GetParameter.
const patchingPolicy = `{
	"Version": "2012-10-17",
	"Statement": [
		{
			"Sid": "PatchManagerScan",
			"Effect": "Allow",
			"Action": [
				"ssm:GetDeployablePatchSnapshotForInstance",
				"ssm:PutInventory",
				"ssm:PutComplianceItems"
			],
			"Resource": "*"
		},
		{
			"Sid": "PatchBaselineDocument",
			"Effect": "Allow",
			"Action": ["ssm:GetDocument", "ssm:DescribeDocument"],
			"Resource": "arn:aws:ssm:*::document/AWS-RunPatchBaseline"
		},
		{
			"Sid": "PatchManagerBuckets",
			"Effect": "Allow",
			"Action": "s3:GetObject",
			"Resource": [
				"arn:aws:s3:::aws-ssm-*/*",
				"arn:aws:s3:::patch-baseline-snapshot-*/*",
				"arn:aws:s3:::aws-patch-manager-*/*"
			]
		}
	]
}`

// patchDocument builds the Run Command document for scan and inPlace.
func patchDocument(p *Ec2InstancePatchingArgs) (string, error) {
	type step struct {
		Action string                 `json:"action"`
		Name   string                 `json:"name"`
		Inputs map[string]interface{} `json:"inputs"`
	}
	shell := func(name string, lines ...string) step {
		return step{Action: "aws:runShellScript", Name: name, Inputs: map[string]interface{}{"runCommand": lines}}
	}
	var steps []step
	if p.Method == patchInPlace {
		// AL2023 is locked to its release; new fixes only appear in new
		// releases, so move to the latest rather than patch within the lock.
		steps = append(steps, shell("upgrade",
			"set -euo pipefail",
			"dnf upgrade --releasever=latest -y",
		))
		if p.Reboot != "never" {
			// 194 makes Run Command reboot and run this step again; /run is
			// cleared by the reboot, so the second run passes.
			steps = append(steps, shell("rebootIfNeeded",
				"if [ -f /run/smart-restart/reboot-hint-marker ]; then exit 194; fi",
			))
		}
	}
	steps = append(steps,
		step{Action: "aws:runDocument", Name: "scan", Inputs: map[string]interface{}{
			"documentType":       "SSMDocument",
			"documentPath":       "AWS-RunPatchBaseline",
			"documentParameters": map[string]string{"Operation": "Scan"},
		}},
		shell("releaseCheck", releaseCheckScript...),
	)
	b, err := json.Marshal(map[string]interface{}{
		"schemaVersion": "2.2",
		"description":   fmt.Sprintf("Anvil patching (%s): %s", p.Method, describePatching(p)),
		"mainSteps":     steps,
	})
	if err != nil {
		return "", fmt.Errorf("failed to marshal patching document: %w", err)
	}
	return string(b), nil
}

// releaseCheckScript records whether the box runs the latest AL2023
// release, as a custom compliance item next to the patch scan: Patch
// Manager only checks within the locked release, so a box on an old release
// can look compliant.
var releaseCheckScript = []string{
	"set -uo pipefail",
	`TOKEN=$(curl -sX PUT http://169.254.169.254/latest/api/token -H 'X-aws-ec2-metadata-token-ttl-seconds: 60')`,
	`ID=$(curl -s -H "X-aws-ec2-metadata-token: $TOKEN" http://169.254.169.254/latest/meta-data/instance-id)`,
	`REGION=$(curl -s -H "X-aws-ec2-metadata-token: $TOKEN" http://169.254.169.254/latest/meta-data/placement/region)`,
	`CURRENT=$(rpm -q system-release --qf '%{VERSION}')`,
	`LATEST=$(dnf -q --releasever=latest repoquery --latest-limit=1 --qf '%{VERSION}' system-release 2>/dev/null | tail -1)`,
	`if [ -z "$LATEST" ]; then echo "could not read the latest release"; exit 1; fi`,
	`if [ "$CURRENT" = "$LATEST" ]; then STATUS=COMPLIANT; else STATUS=NON_COMPLIANT; fi`,
	`echo "AL2023 release: $CURRENT (latest $LATEST): $STATUS"`,
	`aws ssm put-compliance-items --region "$REGION" --resource-id "$ID" --resource-type ManagedInstance ` +
		`--compliance-type Custom:AL2023Release --execution-summary ExecutionTime=$(date -u +%Y-%m-%dT%H:%M:%SZ) ` +
		`--items "[{\"Id\":\"release\",\"Title\":\"AL2023 $CURRENT (latest $LATEST)\",\"Severity\":\"HIGH\",\"Status\":\"$STATUS\"}]"`,
}

func describePatching(p *Ec2InstancePatchingArgs) string {
	parts := []string{}
	if p.Method == patchInPlace {
		parts = append(parts, "upgrade to the latest AL2023 release")
		if p.Reboot != "never" {
			parts = append(parts, "reboot if needed")
		}
	}
	parts = append(parts, "Patch Manager scan", "release check")
	return strings.Join(parts, ", ")
}
