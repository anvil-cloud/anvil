package ec2instance

import "testing"

func TestValidateStorage(t *testing.T) {
	sched := Ec2InstanceScheduleArgs{Cron: "0 3 ? * * *"}
	tests := []struct {
		name string
		s    *Ec2InstanceStorageArgs
		want string
	}{
		{"none", nil, ""},
		{"root", &Ec2InstanceStorageArgs{Root: &Ec2InstanceRootVolumeArgs{Size: 30}}, ""},
		{"root too big", &Ec2InstanceStorageArgs{Root: &Ec2InstanceRootVolumeArgs{Size: 70000}}, "storage.root.size"},
		{"data", &Ec2InstanceStorageArgs{Data: &Ec2InstanceDataVolumeArgs{Size: 100}}, ""},
		{"data zero", &Ec2InstanceStorageArgs{Data: &Ec2InstanceDataVolumeArgs{}}, "storage.data.size"},
		{"bad onDestroy", &Ec2InstanceStorageArgs{Data: &Ec2InstanceDataVolumeArgs{Size: 1, OnDestroy: "keep"}}, "onDestroy"},
		{"backup", &Ec2InstanceStorageArgs{Backup: &Ec2InstanceBackupArgs{Schedule: sched, Retention: 7}}, ""},
		{"backup no retention", &Ec2InstanceStorageArgs{Backup: &Ec2InstanceBackupArgs{Schedule: sched}}, "retention"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			wantErr(t, validateStorage("app", tt.s), tt.want)
		})
	}
}

func TestCheckStorageChanges(t *testing.T) {
	root := func(n int) *Ec2InstanceStorageArgs {
		return &Ec2InstanceStorageArgs{Root: &Ec2InstanceRootVolumeArgs{Size: n}}
	}
	img := &imageInfo{rootSize: 8}
	wantErr(t, checkStorageChanges("app", root(4), nil, nil, img), "smaller than the image")
	wantErr(t, checkStorageChanges("app", root(20), &existingInstance{rootSize: 30}, nil, img), "can't shrink")
	wantErr(t, checkStorageChanges("app", root(40), &existingInstance{rootSize: 30}, nil, img), "")
	data := &Ec2InstanceStorageArgs{Data: &Ec2InstanceDataVolumeArgs{Size: 50}}
	wantErr(t, checkStorageChanges("app", data, nil, &existingVolume{size: 100}, nil), "can't shrink")
}
