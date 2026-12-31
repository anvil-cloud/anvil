package dnsrecord

import (
	"context"
	"fmt"
	"net/http"
	"net/url"

	"github.com/anvil-cloud/anvil/provider/internal/cfrule"
)

// cloudflareZone is a Cloudflare zone, reached with CLOUDFLARE_API_TOKEN.
type cloudflareZone struct {
	api     *cfrule.Client
	id      string
	comment string
}

func openCloudflare(in ValidationRecordArgs) (zone, error) {
	c, err := cfrule.NewClient("add the certificate's validation record in Cloudflare")
	if err != nil {
		return nil, err
	}
	return &cloudflareZone{c, in.ZoneID, in.Comment}, nil
}

func (z *cloudflareZone) find(ctx context.Context, name string) (string, error) {
	var records []struct {
		Content string `json:"content"`
	}
	_, err := z.api.Do(ctx, http.MethodGet, fmt.Sprintf("/zones/%s/dns_records?type=CNAME&name=%s", z.id, url.QueryEscape(name)), nil, &records)
	if err != nil || len(records) == 0 {
		return "", err
	}
	return records[0].Content, nil
}

func (z *cloudflareZone) types(ctx context.Context, name string) ([]string, error) {
	var records []struct {
		Type string `json:"type"`
	}
	if _, err := z.api.Do(ctx, http.MethodGet, fmt.Sprintf("/zones/%s/dns_records?name=%s", z.id, url.QueryEscape(name)), nil, &records); err != nil {
		return nil, err
	}
	var types []string
	for _, r := range records {
		types = append(types, r.Type)
	}
	return types, nil
}

func (z *cloudflareZone) add(ctx context.Context, name, value string) error {
	_, err := z.api.Do(ctx, http.MethodPost, fmt.Sprintf("/zones/%s/dns_records", z.id), map[string]any{
		"type": "CNAME", "name": name, "content": value, "ttl": 60,
		"proxied": false, // ACM must see the record itself
		"comment": z.comment,
	}, nil)
	return err
}
