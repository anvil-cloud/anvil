package dnsrecord

import (
	"context"
	"fmt"

	"github.com/aws/aws-sdk-go-v2/aws"
	awsconfig "github.com/aws/aws-sdk-go-v2/config"
	"github.com/aws/aws-sdk-go-v2/credentials/stscreds"
	"github.com/aws/aws-sdk-go-v2/service/route53"
	r53types "github.com/aws/aws-sdk-go-v2/service/route53/types"
	"github.com/aws/aws-sdk-go-v2/service/sts"
)

// route53Zone is a public hosted zone.
type route53Zone struct {
	api *route53.Client
	id  string
}

// openRoute53 uses the deploy credentials, or roleArn for a zone in another
// account.
func openRoute53(ctx context.Context, in ValidationRecordArgs) (zone, error) {
	cfg, err := awsconfig.LoadDefaultConfig(ctx, awsconfig.WithRegion("us-east-1"))
	if err != nil {
		return nil, fmt.Errorf("loading AWS credentials: %w", err)
	}
	if in.RoleArn != "" {
		cfg.Credentials = aws.NewCredentialsCache(stscreds.NewAssumeRoleProvider(sts.NewFromConfig(cfg), in.RoleArn,
			func(o *stscreds.AssumeRoleOptions) { o.RoleSessionName = "anvil-dns" }))
	}
	return &route53Zone{route53.NewFromConfig(cfg), in.ZoneID}, nil
}

func (z *route53Zone) find(ctx context.Context, name string) (string, error) {
	out, err := z.api.ListResourceRecordSets(ctx, &route53.ListResourceRecordSetsInput{
		HostedZoneId:    aws.String(z.id),
		StartRecordName: aws.String(name),
		StartRecordType: r53types.RRTypeCname,
		MaxItems:        aws.Int32(1),
	})
	if err != nil {
		return "", err
	}
	for _, r := range out.ResourceRecordSets {
		if clean(aws.ToString(r.Name)) == name && r.Type == r53types.RRTypeCname && len(r.ResourceRecords) > 0 {
			return aws.ToString(r.ResourceRecords[0].Value), nil
		}
	}
	return "", nil
}

func (z *route53Zone) types(ctx context.Context, name string) ([]string, error) {
	out, err := z.api.ListResourceRecordSets(ctx, &route53.ListResourceRecordSetsInput{
		HostedZoneId:    aws.String(z.id),
		StartRecordName: aws.String(name), // sorted by name, then type
	})
	if err != nil {
		return nil, err
	}
	var types []string
	for _, r := range out.ResourceRecordSets {
		if clean(aws.ToString(r.Name)) == name {
			types = append(types, string(r.Type))
		}
	}
	return types, nil
}

func (z *route53Zone) add(ctx context.Context, name, value string) error {
	_, err := z.api.ChangeResourceRecordSets(ctx, &route53.ChangeResourceRecordSetsInput{
		HostedZoneId: aws.String(z.id),
		ChangeBatch: &r53types.ChangeBatch{Changes: []r53types.Change{{
			Action: r53types.ChangeActionCreate, // never UPSERT: works with an add-only role
			ResourceRecordSet: &r53types.ResourceRecordSet{
				Name:            aws.String(name),
				Type:            r53types.RRTypeCname,
				TTL:             aws.Int64(60),
				ResourceRecords: []r53types.ResourceRecord{{Value: aws.String(value)}},
			},
		}}},
	})
	return err
}
