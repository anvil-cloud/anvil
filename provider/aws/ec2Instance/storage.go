package ec2instance

import (
	"fmt"

	provider "github.com/anvil-cloud/anvil/provider/internal/shared"
	"github.com/pulumi/pulumi-aws/sdk/v7/go/aws/ebs"
	"github.com/pulumi/pulumi-aws/sdk/v7/go/aws/ec2"
	"github.com/pulumi/pulumi/sdk/v3/go/pulumi"
)

// Ec2InstanceRootVolumeArgs sizes the root volume (always encrypted gp3).
type Ec2InstanceRootVolumeArgs struct {
	// Size in GiB. At least the image's size. Can grow, never shrink.
	// Default: the image's size.
	Size int `pulumi:"size,optional"`
}

// Ec2InstanceDataVolumeArgs is a separate encrypted gp3 volume that survives
// the instance being replaced. It appears at /dev/sdf; format and mount it
// in userData (it can attach a moment after first boot, so wait for it).
type Ec2InstanceDataVolumeArgs struct {
	// Size in GiB (1–65,536). Can grow, never shrink.
	Size int `pulumi:"size"`

	// OnDestroy is what happens to the volume when the instance component is
	// removed: "snapshot" (take a final snapshot, then delete), "retain"
	// (keep the volume) or "delete". Default: "snapshot".
	OnDestroy string `pulumi:"onDestroy,optional"`
}

// Ec2InstanceBackupArgs backs up the data volume (or the root volume when
// there's none) with AWS Backup.
type Ec2InstanceBackupArgs struct {
	// Schedule is when backups run.
	Schedule Ec2InstanceScheduleArgs `pulumi:"schedule"`

	// Retention is how many days each backup is kept.
	Retention int `pulumi:"retention"`
}

// Ec2InstanceStorageArgs sizes the root volume, adds a data volume, and
// backs them up.
type Ec2InstanceStorageArgs struct {
	Root   *Ec2InstanceRootVolumeArgs `pulumi:"root,optional"`
	Data   *Ec2InstanceDataVolumeArgs `pulumi:"data,optional"`
	Backup *Ec2InstanceBackupArgs     `pulumi:"backup,optional"`
}

const (
	maxVolumeGiB   = 65536
	dataDeviceName = "/dev/sdf"
)

func validateStorage(name string, s *Ec2InstanceStorageArgs) error {
	if s == nil {
		return nil
	}
	if s.Root != nil && (s.Root.Size < 0 || s.Root.Size > maxVolumeGiB) {
		return fmt.Errorf("ec2 instance %q: storage.root.size must be 1–%d GiB, got %d", name, maxVolumeGiB, s.Root.Size)
	}
	if d := s.Data; d != nil {
		if d.Size < 1 || d.Size > maxVolumeGiB {
			return fmt.Errorf("ec2 instance %q: storage.data.size must be 1–%d GiB, got %d", name, maxVolumeGiB, d.Size)
		}
		switch d.OnDestroy {
		case "", "snapshot", "retain", "delete":
		default:
			return fmt.Errorf("ec2 instance %q: storage.data.onDestroy must be \"snapshot\", \"retain\" or \"delete\", got %q", name, d.OnDestroy)
		}
	}
	if b := s.Backup; b != nil {
		if err := validateSchedule(name, "storage.backup.schedule", b.Schedule); err != nil {
			return err
		}
		if b.Retention < 1 {
			return fmt.Errorf("ec2 instance %q: storage.backup.retention must be at least 1 day, got %d", name, b.Retention)
		}
	}
	return nil
}

// checkStorageChanges compares sizes with what's deployed: volumes can't
// shrink, and the root can't be smaller than the image.
func checkStorageChanges(name string, s *Ec2InstanceStorageArgs, existing *existingInstance, existingData *existingVolume, img *imageInfo) error {
	if s == nil {
		return nil
	}
	if s.Root != nil && s.Root.Size > 0 {
		if img != nil && img.rootSize > 0 && s.Root.Size < img.rootSize {
			return fmt.Errorf("ec2 instance %q: storage.root.size %d GiB is smaller than the image (%d GiB)", name, s.Root.Size, img.rootSize)
		}
		if existing != nil && existing.rootSize > 0 && s.Root.Size < existing.rootSize {
			return fmt.Errorf("ec2 instance %q: storage.root.size %d → %d GiB: EBS volumes can't shrink", name, existing.rootSize, s.Root.Size)
		}
	}
	if s.Data != nil && existingData != nil && s.Data.Size < existingData.size {
		return fmt.Errorf("ec2 instance %q: storage.data.size %d → %d GiB: EBS volumes can't shrink", name, existingData.size, s.Data.Size)
	}
	return nil
}

// rootBlockDevice is the instance's root volume: encrypted gp3, deleted with
// the instance (data that must survive goes on storage.data).
func rootBlockDevice(s *Ec2InstanceStorageArgs, kmsKeyArn pulumi.StringInput) pulumi.Map {
	root := pulumi.Map{
		"encrypted":           pulumi.Bool(true),
		"volumeType":          pulumi.String("gp3"),
		"deleteOnTermination": pulumi.Bool(true),
		"tags":                pulumi.StringMap{"ManagedBy": pulumi.String("anvil")},
	}
	if s != nil && s.Root != nil && s.Root.Size > 0 {
		root["volumeSize"] = pulumi.Int(s.Root.Size)
	}
	if kmsKeyArn != nil {
		root["kmsKeyId"] = kmsKeyArn
	}
	return root
}

// createDataVolume makes the data volume in the instance's zone and attaches
// it at /dev/sdf. The volume isn't a child of the instance's lifecycle: when
// the instance is replaced, only the attachment is.
func createDataVolume(ctx *pulumi.Context, name, physical string, d *Ec2InstanceDataVolumeArgs, kmsKeyArn pulumi.StringInput, instance *ec2.Instance, parent pulumi.Resource) (*ebs.Volume, error) {
	volumeArgs := &ebs.VolumeArgs{
		AvailabilityZone: instance.AvailabilityZone,
		Size:             pulumi.Int(d.Size),
		Type:             pulumi.String("gp3"),
		Encrypted:        pulumi.Bool(true),
		Tags: pulumi.StringMap{
			"Name":      pulumi.String(physical),
			"ManagedBy": pulumi.String("anvil"),
		},
	}
	if kmsKeyArn != nil {
		volumeArgs.KmsKeyId = kmsKeyArn
	}
	// A volume can't move zones. If the instance ever lands in another zone
	// (an explicit subnetId change), attaching fails loudly instead of the
	// volume being replaced and its data lost.
	opts := []pulumi.ResourceOption{pulumi.Parent(parent), pulumi.IgnoreChanges([]string{"availabilityZone"})}
	switch d.OnDestroy {
	case "", "snapshot":
		volumeArgs.FinalSnapshot = pulumi.Bool(true)
	case "retain":
		opts = append(opts, pulumi.RetainOnDelete(true))
	}
	vol, err := ebs.NewVolume(ctx, name+"-data", volumeArgs, opts...)
	if err != nil {
		return nil, fmt.Errorf("failed to create data volume for %q: %w", name, err)
	}
	if _, err := ec2.NewVolumeAttachment(ctx, name+"-data-attachment", &ec2.VolumeAttachmentArgs{
		DeviceName: pulumi.String(dataDeviceName),
		VolumeId:   vol.ID(),
		InstanceId: instance.ID(),
		// Stop the box before detaching so writes aren't cut off mid-flight.
		StopInstanceBeforeDetaching: pulumi.Bool(true),
		// A volume attaches to one instance at a time: on a replacement,
		// detach from the old box before attaching to the new one.
	}, pulumi.Parent(parent), pulumi.DeleteBeforeReplace(true)); err != nil {
		return nil, fmt.Errorf("failed to attach data volume for %q: %w", name, err)
	}
	return vol, nil
}

func dataVolumePhysicalName(stage, name, stageId string) string {
	return provider.PhysicalName(stage, name+"-data", "volume", stageId)
}
