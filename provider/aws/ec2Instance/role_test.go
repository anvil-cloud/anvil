package ec2instance

import (
	"encoding/json"
	"testing"
)

func TestPinPolicyDocument(t *testing.T) {
	doc, err := pinPolicyDocument([]string{"3.1.2.3", "3.1.2.4"})
	if err != nil {
		t.Fatal(err)
	}
	var p struct {
		Statement []struct {
			Effect, Action, Resource string
			Condition                map[string]map[string]interface{}
		}
	}
	if err := json.Unmarshal([]byte(doc), &p); err != nil {
		t.Fatal(err)
	}
	s := p.Statement[0]
	if s.Effect != "Deny" || s.Action != "*" || s.Resource != "*" {
		t.Errorf("statement = %+v, want Deny * on *", s)
	}
	c := s.Condition
	if c["StringNotEquals"]["aws:SourceVpc"] != "${aws:EC2InstanceSourceVPC}" {
		t.Error("must compare aws:SourceVpc with the instance's own VPC")
	}
	if c["Null"]["ec2:SourceInstanceARN"] != "false" {
		t.Error("must only apply to instance credentials")
	}
	if c["BoolIfExists"]["aws:ViaAWSService"] != "false" {
		t.Error("must exempt calls AWS services make on the instance's behalf")
	}
	ips, _ := c["NotIpAddress"]["aws:SourceIp"].([]interface{})
	if len(ips) != 2 || ips[0] != "3.1.2.3/32" {
		t.Errorf("NAT IPs = %v, want /32s", ips)
	}

	noNat, _ := pinPolicyDocument(nil)
	var q struct {
		Statement []struct{ Condition map[string]interface{} }
	}
	_ = json.Unmarshal([]byte(noNat), &q)
	if _, ok := q.Statement[0].Condition["NotIpAddress"]; ok {
		t.Error("without NAT, there are no IPs to allow")
	}
}

func TestPinCredentialsDefault(t *testing.T) {
	if !pinCredentials(Ec2InstanceArgs{}) {
		t.Error("pinned by default")
	}
	off := false
	if pinCredentials(Ec2InstanceArgs{PinCredentials: &off}) {
		t.Error("pinCredentials: false opts out")
	}
}
