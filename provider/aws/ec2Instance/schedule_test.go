package ec2instance

import (
	"net"
	"testing"
)

func mustParse(t *testing.T, cidr string) (net.IP, *net.IPNet) {
	t.Helper()
	ip, n, err := net.ParseCIDR(cidr)
	if err != nil {
		t.Fatal(err)
	}
	return ip, n
}

func TestValidateSchedule(t *testing.T) {
	tests := []struct {
		s    Ec2InstanceScheduleArgs
		want string
	}{
		{Ec2InstanceScheduleArgs{Cron: "0 3 ? * SUN *"}, ""},
		{Ec2InstanceScheduleArgs{Cron: "0 3 ? * SUN *", Timezone: "Australia/Sydney"}, ""},
		{Ec2InstanceScheduleArgs{Cron: "0 3 * * 0"}, "needs six fields"},
		{Ec2InstanceScheduleArgs{Cron: "0 3 1 * MON *"}, "must be \"?\""},
		{Ec2InstanceScheduleArgs{Cron: "0 3 ? * SUN *", Timezone: "Sydney"}, "not an IANA timezone"},
	}
	for _, tt := range tests {
		t.Run(tt.s.Cron+" "+tt.s.Timezone, func(t *testing.T) {
			wantErr(t, validateSchedule("app", "schedule", tt.s), tt.want)
		})
	}
}

func TestCronForms(t *testing.T) {
	s := Ec2InstanceScheduleArgs{Cron: "0 8 ? * MON-FRI *"}
	if got := awsCron(s); got != "cron(0 8 ? * MON-FRI *)" {
		t.Errorf("awsCron = %q", got)
	}
	if got := unixCron(s); got != "0 8 * * MON-FRI" {
		t.Errorf("unixCron = %q", got)
	}
	if got := timezoneOrUTC(s); got != "UTC" {
		t.Errorf("timezone = %q", got)
	}
}
