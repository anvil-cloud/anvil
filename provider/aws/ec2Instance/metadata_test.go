package ec2instance

import "testing"

func TestWeakensImds(t *testing.T) {
	tests := []struct {
		name  string
		hatch map[string]interface{}
		weak  bool
	}{
		{"no hatch", nil, false},
		{"unrelated hatch", map[string]interface{}{"ebsOptimized": true}, false},
		{"tokens required", map[string]interface{}{"metadataOptions": map[string]interface{}{"httpTokens": "required"}}, false},
		{"tokens optional", map[string]interface{}{"metadataOptions": map[string]interface{}{"httpTokens": "optional"}}, true},
		{"hop limit 2", map[string]interface{}{"metadataOptions": map[string]interface{}{"httpPutResponseHopLimit": float64(2)}}, true},
		{"hop limit 1", map[string]interface{}{"metadataOptions": map[string]interface{}{"httpPutResponseHopLimit": 1}}, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got, _ := weakensImds(tt.hatch); got != tt.weak {
				t.Errorf("weakensImds = %v, want %v", got, tt.weak)
			}
		})
	}
}

func TestCheckImds(t *testing.T) {
	weak := map[string]map[string]interface{}{"ec2Instance": {"metadataOptions": map[string]interface{}{"httpTokens": "optional"}}}
	wantErr(t, checkImds(nil, "app", Ec2InstanceArgs{Hatch: weak}, nil), "justification")
	wantErr(t, checkImds(nil, "app", Ec2InstanceArgs{Hatch: weak, ImdsV1: &Ec2InstanceImdsV1Args{Justification: "vendor"}}, nil), "")
	wantErr(t, checkImds(nil, "app", Ec2InstanceArgs{ImdsV1: &Ec2InstanceImdsV1Args{Justification: "x"}}, nil), "Remove imdsV1")
}
