package certificate

import (
	"strings"
	"sync"
	"testing"

	"github.com/pulumi/pulumi/sdk/v3/go/common/resource"
	"github.com/pulumi/pulumi/sdk/v3/go/pulumi"
)

type mocks struct {
	mu       sync.Mutex
	types    map[string]string
	ins      map[string]resource.PropertyMap
	retained map[string]bool
}

func (m *mocks) NewResource(args pulumi.MockResourceArgs) (string, resource.PropertyMap, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.types[args.Name], m.ins[args.Name] = args.TypeToken, args.Inputs
	if args.RegisterRPC != nil {
		m.retained[args.Name] = args.RegisterRPC.GetRetainOnDelete()
	}
	outs := args.Inputs.Copy()
	switch args.TypeToken {
	case "aws:acm/certificate:Certificate":
		outs["arn"] = resource.NewStringProperty("arn:aws:acm:us-east-1:111111111111:certificate/aaa")
		var options []resource.PropertyValue
		names := []resource.PropertyValue{args.Inputs["domainName"]}
		if sans, ok := args.Inputs["subjectAlternativeNames"]; ok {
			names = append(names, sans.ArrayValue()...)
		}
		for _, n := range names {
			options = append(options, resource.NewObjectProperty(resource.PropertyMap{
				"domainName":          n,
				"resourceRecordName":  resource.NewStringProperty("_x." + strings.TrimPrefix(n.StringValue(), "*.") + "."),
				"resourceRecordValue": resource.NewStringProperty("_y.acm-validations.aws."),
				"resourceRecordType":  resource.NewStringProperty("CNAME"),
			}))
		}
		outs["domainValidationOptions"] = resource.NewArrayProperty(options)
	case "anvil:dns:ValidationRecord":
		outs["fqdn"] = args.Inputs["name"]
	}
	return args.Name + "_id", outs, nil
}

func (m *mocks) Call(args pulumi.MockCallArgs) (resource.PropertyMap, error) {
	if args.Token == "aws:route53/getZone:getZone" {
		return resource.PropertyMap{"zoneId": resource.NewStringProperty("Z1")}, nil
	}
	return resource.PropertyMap{}, nil
}

func run(t *testing.T, args CertificateArgs) *mocks {
	t.Helper()
	m := &mocks{types: map[string]string{}, ins: map[string]resource.PropertyMap{}, retained: map[string]bool{}}
	err := pulumi.RunErr(func(ctx *pulumi.Context) error {
		_, err := NewCertificate(ctx, "app", args)
		return err
	}, pulumi.WithMocks("project", "stack", m))
	if err != nil {
		t.Fatal(err)
	}
	return m
}

func TestCertificateIsKeptAndDefaultsToCloudFrontRegion(t *testing.T) {
	m := run(t, CertificateArgs{Domains: []string{"app.example.com"}})
	if !m.retained["app-cert"] {
		t.Error("destroy would delete the certificate")
	}
	if got := m.ins["app-cert"]["region"].StringValue(); got != "us-east-1" {
		t.Errorf("region = %s", got)
	}
	m = run(t, CertificateArgs{Domains: []string{"api.example.com"}, Region: "ap-southeast-2"})
	for _, r := range []string{"app-cert", "app-cert-validation"} {
		if got := m.ins[r]["region"].StringValue(); got != "ap-southeast-2" {
			t.Errorf("%s region = %s", r, got)
		}
	}
}
