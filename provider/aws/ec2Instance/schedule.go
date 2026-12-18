package ec2instance

import (
	"fmt"
	"strings"
	"time"
)

// Ec2InstanceScheduleArgs is Anvil's schedule shape: an AWS cron expression
// and an IANA timezone.
type Ec2InstanceScheduleArgs struct {
	// Cron is an AWS cron expression with six fields, e.g. "0 3 ? * SUN *".
	Cron string `pulumi:"cron"`

	// Timezone is an IANA timezone, e.g. "Australia/Sydney". Default: "UTC".
	Timezone string `pulumi:"timezone,optional"`
}

func validateSchedule(name, field string, s Ec2InstanceScheduleArgs) error {
	fields := strings.Fields(s.Cron)
	if len(fields) != 6 {
		return fmt.Errorf("ec2 instance %q: %s.cron %q needs six fields (minute hour day-of-month month day-of-week year), e.g. \"0 3 ? * SUN *\"", name, field, s.Cron)
	}
	if fields[2] != "?" && fields[4] != "?" {
		return fmt.Errorf("ec2 instance %q: %s.cron %q: one of day-of-month or day-of-week must be \"?\"", name, field, s.Cron)
	}
	if s.Timezone != "" {
		if _, err := time.LoadLocation(s.Timezone); err != nil {
			return fmt.Errorf("ec2 instance %q: %s.timezone %q is not an IANA timezone, e.g. \"Australia/Sydney\"", name, field, s.Timezone)
		}
	}
	return nil
}

func timezoneOrUTC(s Ec2InstanceScheduleArgs) string {
	if s.Timezone == "" {
		return "UTC"
	}
	return s.Timezone
}

// awsCron is the expression for services that take cron(...) (AWS Backup,
// Systems Manager maintenance windows).
func awsCron(s Ec2InstanceScheduleArgs) string {
	return "cron(" + s.Cron + ")"
}

// unixCron converts Anvil's six-field AWS cron to the five-field form Auto
// Scaling scheduled actions take: drop the year, and "?" becomes "*".
func unixCron(s Ec2InstanceScheduleArgs) string {
	fields := strings.Fields(s.Cron)
	if len(fields) == 6 {
		fields = fields[:5]
	}
	for i, f := range fields {
		if f == "?" {
			fields[i] = "*"
		}
	}
	return strings.Join(fields, " ")
}
