package ec2instance

import "testing"

func TestValidateSpot(t *testing.T) {
	args := baseArgs()
	args.Spot = &Ec2InstanceSpotArgs{}
	wantErr(t, validateSpot("app", args), "spot.enabled must be true")
	args.Spot = &Ec2InstanceSpotArgs{Enabled: true, OnInterruption: "terminate"}
	wantErr(t, validateSpot("app", args), "onInterruption")
	args.Spot = &Ec2InstanceSpotArgs{Enabled: true, OnInterruption: "stop"}
	wantErr(t, validateSpot("app", args), "")
	args.Scaling = &Ec2InstanceScalingArgs{Min: 1, Max: 2}
	wantErr(t, validateSpot("app", args), "doesn't apply with scaling")
}

func TestCheckHibernation(t *testing.T) {
	args := baseArgs()
	args.Spot = &Ec2InstanceSpotArgs{Enabled: true, OnInterruption: "hibernate"}
	small := &instanceTypeInfo{memoryMiB: 2048, hibernationSupported: true}
	img := &imageInfo{rootSize: 8}

	wantErr(t, checkHibernation("app", args, small, img), "storage.root.size 0 GiB")
	args.Storage = &Ec2InstanceStorageArgs{Root: &Ec2InstanceRootVolumeArgs{Size: 10}}
	wantErr(t, checkHibernation("app", args, small, img), "")
	wantErr(t, checkHibernation("app", args, &instanceTypeInfo{memoryMiB: 2048}, img), "doesn't support hibernation")
	wantErr(t, checkHibernation("app", args, &instanceTypeInfo{memoryMiB: 160 * 1024, hibernationSupported: true}, img), "less than 150 GiB")
}
