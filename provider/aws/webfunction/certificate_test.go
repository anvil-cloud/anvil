package webfunction

import (
	"context"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/anvil-cloud/anvil/provider/internal/cert"
	"github.com/anvil-cloud/anvil/provider/sites"
	"github.com/pulumi/pulumi/sdk/v3/go/common/resource"
	"github.com/pulumi/pulumi/sdk/v3/go/pulumi"
)

const (
	devCert   = "arn:aws:acm:us-east-1:111111111111:certificate/aaa"
	otherCert = "arn:aws:acm:us-east-1:222222222222:certificate/bbb"
)

// domainMocks answers for account 111111111111 with a Route53 zone, and
// records every lookup and which resources are kept on delete.
type domainMocks struct {
	recorder
	calls    []string
	retained map[string]bool
	replace  map[string][]string
}

func (m *domainMocks) NewResource(args pulumi.MockResourceArgs) (string, resource.PropertyMap, error) {
	id, outs, err := m.recorder.NewResource(args)
	m.mu.Lock()
	defer m.mu.Unlock()
	if args.RegisterRPC != nil {
		m.retained[args.Name] = args.RegisterRPC.GetRetainOnDelete()
		m.replace[args.Name] = args.RegisterRPC.GetReplaceOnChanges()
	}
	if args.TypeToken == "aws:acm/certificate:Certificate" {
		outs["arn"] = resource.NewStringProperty(devCert)
		outs["domainValidationOptions"] = resource.NewArrayProperty([]resource.PropertyValue{
			resource.NewObjectProperty(resource.PropertyMap{
				"domainName":          args.Inputs["domainName"],
				"resourceRecordName":  resource.NewStringProperty("_x.api.dev.example.com."),
				"resourceRecordValue": resource.NewStringProperty("_y.acm-validations.aws."),
				"resourceRecordType":  resource.NewStringProperty("CNAME"),
			}),
		})
	}
	return id, outs, err
}

func (m *domainMocks) Call(args pulumi.MockCallArgs) (resource.PropertyMap, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.calls = append(m.calls, args.Token)
	switch args.Token {
	case "aws:index/getCallerIdentity:getCallerIdentity":
		return resource.PropertyMap{"accountId": resource.NewStringProperty("111111111111")}, nil
	case "aws:route53/getZone:getZone":
		return resource.PropertyMap{"zoneId": resource.NewStringProperty("Z1")}, nil
	}
	return resource.PropertyMap{}, nil
}

func (m *domainMocks) called(token string) bool {
	return slices.ContainsFunc(m.calls, func(c string) bool { return strings.Contains(c, token) })
}

func (m *domainMocks) names(typePart string) []string {
	var out []string
	for name, t := range m.types {
		if strings.Contains(t, typePart) {
			out = append(out, name)
		}
	}
	slices.Sort(out)
	return out
}

func runDomain(t *testing.T, names []string, args WebFunctionArgs) (*domainMocks, error) {
	t.Helper()
	old := cert.Describe
	cert.Describe = func(context.Context, string) (*cert.Details, error) {
		return &cert.Details{Status: "ISSUED", Names: names}, nil
	}
	defer func() { cert.Describe = old }()

	zip, _ := filepath.Abs("testdata/server.zip")
	t.Setenv("PULUMI_CONFIG", `{"anvil:stage":"dev","anvil:stageId":"abc123","anvil:environment":"nonprod","anvil:fn-api":"`+zip+`"}`)
	m := &domainMocks{
		recorder: recorder{mu: sync.Mutex{}, types: map[string]string{}, ins: map[string]resource.PropertyMap{}},
		retained: map[string]bool{}, replace: map[string][]string{},
	}
	args.Entry, args.Domain = "services/api/server", "api.example.com"
	err := pulumi.RunErr(func(ctx *pulumi.Context) error {
		_, err := NewWebFunction(ctx, "api", args)
		return err
	}, pulumi.WithMocks("project", "stack", m))
	return m, err
}

func nonprod(arns ...string) *sites.SiteCertificateArgs {
	return &sites.SiteCertificateArgs{Nonprod: pulumi.ToStringArray(arns)}
}

func TestOwnCertificateTouchesNoDNS(t *testing.T) {
	m, err := runDomain(t, []string{"api.dev.example.com"}, WebFunctionArgs{CertificateArn: nonprod(otherCert, devCert)})
	if err != nil {
		t.Fatal(err)
	}
	viewer := m.ins["api-cdn"]["viewerCertificate"].ObjectValue()
	if got := viewer["acmCertificateArn"].StringValue(); got != devCert {
		t.Errorf("CloudFront certificate = %s, want this account's", got)
	}
	if got := append(m.names("aws:acm/"), append(m.names("route53"), m.names("ValidationRecord")...)...); len(got) > 0 {
		t.Errorf("created %v, want no certificate or DNS record", got)
	}
	if m.called("route53") || m.called("cloudflare") {
		t.Errorf("looked up DNS: %v", m.calls)
	}
}

func TestOwnCertificateWithProviderAddsOnlySiteRecords(t *testing.T) {
	m, err := runDomain(t, []string{"*.dev.example.com"}, WebFunctionArgs{
		CertificateArn: nonprod(devCert), Dns: &sites.SiteDnsArgs{Route53: &sites.SiteDnsRoute53Args{}},
	})
	if err != nil {
		t.Fatal(err)
	}
	if got := m.names("route53/record"); !slices.Equal(got, []string{"api-domain-a", "api-domain-aaaa"}) {
		t.Errorf("records = %v", got)
	}
	if got := m.names("aws:acm/"); len(got) > 0 {
		t.Errorf("issued %v", got)
	}
}

func TestOwnCertificateRefused(t *testing.T) {
	cases := map[string]struct {
		covers []string
		arns   []string
		want   string
	}{
		"no certificate for this account": {[]string{"api.dev.example.com"}, []string{otherCert}, "no certificate for account 111111111111"},
		"empty list":                      {nil, nil, "no certificate for account"},
		"stage's address isn't covered":   {[]string{"*.example.com"}, []string{devCert}, "doesn't cover api.dev.example.com"},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			m, err := runDomain(t, c.covers, WebFunctionArgs{CertificateArn: nonprod(c.arns...)})
			if err == nil || !strings.Contains(err.Error(), c.want) {
				t.Errorf("error = %v, want %q", err, c.want)
			}
			if got := m.names("aws:acm/"); len(got) > 0 {
				t.Errorf("issued %v instead of failing", got)
			}
			if got := m.names("cloudfront/distribution"); len(got) > 0 {
				t.Error("changed CloudFront before the check")
			}
			if got := m.names("aws:lambda/"); len(got) > 0 {
				t.Errorf("changed the server before the check: %v", got)
			}
		})
	}
}

// Sites that don't bring a certificate must keep the resources they have.
func TestWithoutOwnCertificateNothingChanges(t *testing.T) {
	want := []string{"api-cert-validation-record", "api-domain-a", "api-domain-aaaa"}
	for name, args := range map[string]WebFunctionArgs{
		"not set":                  {},
		"set for prod stages only": {CertificateArn: &sites.SiteCertificateArgs{Prod: pulumi.ToStringArray([]string{devCert})}},
	} {
		t.Run(name, func(t *testing.T) {
			m, err := runDomain(t, nil, args)
			if err != nil {
				t.Fatal(err)
			}
			if got := m.names("route53/record"); !slices.Equal(got, want) {
				t.Errorf("records = %v, want %v", got, want)
			}
			if got := m.names("aws:acm/"); !slices.Equal(got, []string{"api-cert", "api-cert-validation"}) {
				t.Errorf("certificate resources = %v", got)
			}
			if m.called("getCallerIdentity") {
				t.Error("needs a new AWS permission")
			}
			for _, r := range want {
				if m.retained[r] {
					t.Errorf("%s would be left behind on destroy", r)
				}
			}
		})
	}
}

func TestAddOnlyNeverChangesRecords(t *testing.T) {
	m, err := runDomain(t, nil, WebFunctionArgs{Dns: &sites.SiteDnsArgs{Route53: &sites.SiteDnsRoute53Args{AddOnly: true}}})
	if err != nil {
		t.Fatal(err)
	}
	for _, r := range []string{"api-domain-a", "api-domain-aaaa"} {
		if !m.retained[r] {
			t.Errorf("%s would be deleted", r)
		}
		if !slices.Contains(m.replace[r], "aliases") {
			t.Errorf("%s would be changed in place", r)
		}
	}
	if got := m.types["api-cert-validation-record"]; got != "anvil:dns:ValidationRecord" {
		t.Errorf("validation record is %s, want the add-only one", got)
	}
}
