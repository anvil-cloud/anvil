// Package dnsrecord is an internal Pulumi resource: one ACM validation record
// that Anvil adds and then never touches again. Components create it; it isn't
// in the SDKs.
//
// # Why it exists
//
// ACM gives the same record for every certificate with the same name in one
// account. So the record may already be there, added for another certificate,
// and deleting it would stop that certificate renewing. Pulumi's Route53 and
// Cloudflare resources fail on an existing record or take it over; this one
// reuses it.
//
// # What it guarantees
//
//   - It only reads and adds, so a Route53 role that can only CREATE is enough.
//   - A record that already has the right value is reused.
//   - A record with another value is an error. It's never overwritten.
//   - Destroy leaves the record in DNS.
//
// # How Create runs
//
//  1. Open the zone: Route53 (assuming roleArn if set) or Cloudflare.
//  2. Look for the record. Right value: done. Another value: fail.
//  3. Add it. If that fails because another stack just added the same one,
//     that's fine too.
//
// Preview makes no DNS calls.
//
// # Files
//
// This file is the resource: its inputs, state and lifecycle.
//
//	ensure.go       add the record or reuse it (steps 2 and 3)
//	addresses.go    which address records a name has, for sites
//	route53.go      read and add in Route53
//	cloudflare.go   read and add in Cloudflare
//
// Decisions and their reasons: contributing/design/byo-certificate/design.md.
package dnsrecord

import (
	"context"

	"github.com/pulumi/pulumi-go-provider/infer"
)

// Token is the resource type components register.
const Token = "anvil:dns:ValidationRecord"

// ValidationRecord is the resource.
type ValidationRecord struct{}

// ValidationRecordArgs are its inputs.
type ValidationRecordArgs struct {
	// Provider is "route53" or "cloudflare".
	Provider string `pulumi:"provider" provider:"replaceOnChanges"`
	ZoneID   string `pulumi:"zoneId" provider:"replaceOnChanges"`
	Name     string `pulumi:"name" provider:"replaceOnChanges"`
	Value    string `pulumi:"value" provider:"replaceOnChanges"`
	// RoleArn is assumed for Route53, when the zone is in another account.
	RoleArn string `pulumi:"roleArn,optional"`
	// Comment is shown on the record in Cloudflare.
	Comment string `pulumi:"comment,optional"`
}

// ValidationRecordState is its state.
type ValidationRecordState struct {
	ValidationRecordArgs
	// Fqdn is the record's name, once it exists.
	Fqdn string `pulumi:"fqdn"`
}

func (r *ValidationRecord) Annotate(a infer.Annotator) {
	a.SetToken("dns", "ValidationRecord")
	a.Describe(r, "Internal: one ACM validation record, added if it's missing and never changed or deleted. Created by components.")
}

// Create adds the record, or reuses the one that's already there.
func (r *ValidationRecord) Create(ctx context.Context, req infer.CreateRequest[ValidationRecordArgs]) (infer.CreateResponse[ValidationRecordState], error) {
	in := req.Inputs
	resp := infer.CreateResponse[ValidationRecordState]{
		ID:     clean(in.Name),
		Output: ValidationRecordState{ValidationRecordArgs: in, Fqdn: clean(in.Name)},
	}
	if req.DryRun {
		return resp, nil
	}
	z, err := openZone(ctx, in)
	if err != nil {
		return resp, err
	}
	return resp, ensure(ctx, z, in)
}

// Update only records changed settings (role, comment): the record stays as is.
func (r *ValidationRecord) Update(_ context.Context, req infer.UpdateRequest[ValidationRecordArgs, ValidationRecordState]) (infer.UpdateResponse[ValidationRecordState], error) {
	return infer.UpdateResponse[ValidationRecordState]{
		Output: ValidationRecordState{ValidationRecordArgs: req.Inputs, Fqdn: clean(req.Inputs.Name)},
	}, nil
}

// Delete leaves the record: another certificate may need it to renew.
func (r *ValidationRecord) Delete(context.Context, infer.DeleteRequest[ValidationRecordState]) (infer.DeleteResponse, error) {
	return infer.DeleteResponse{}, nil
}
