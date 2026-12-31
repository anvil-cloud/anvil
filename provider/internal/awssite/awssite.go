// Package awssite is the AWS half of a site: what SvelteKitSite, WebFunction and
// later site components share. aws/certificate also uses its DNS zone and
// validation record code. Not for other components (aws/lambda, aws/bucket).
//
// A site component calls it in this order:
//
//  1. NewHosting: protection, WAF, origin protection, security headers.
//  2. NewSiteDomain: hostnames, certificate and DNS provider. Before the server,
//     so a refused domain leaves a running site as it was.
//  3. Its server: a site Lambda, or NewWebFunctionOrigin.
//  4. BuildCloudFrontArgs: the distribution.
//  5. SiteDomain.PointAt: DNS records sending the hostnames to it.
//
// # Files: custom domains
//
// Start at domain.go. Decisions: contributing/design/site-domains/design.md and
// contributing/design/byo-certificate/design.md.
//
//	domain.go             NewSiteDomain: wires the files below together
//	hostname.go           which hostname a stage serves, and its www pair
//	dnszone.go            which DNS provider, and its zone
//	domain_checks.go      contradictory settings, and warnings
//	existing_records.go   refuse names that already have records
//	certificate.go        use the user's certificate, or issue one
//	validation_record.go  the DNS record that proves a domain to ACM
//	domain_records.go     PointAt: records sending the hostnames to CloudFront
//	keep_dns.go           tells the CLI which records a site must not lose
//
// # Files: hosting
//
//	hosting.go            NewHosting: wires the next four together
//	protection.go         who can call the server
//	origin_protection.go  accept only requests from the user's CDN/proxy
//	security_headers.go   headers CloudFront adds to every response
//	edge_signer.go        Lambda@Edge that signs request bodies (edge-oac)
//	cloudfront.go         the distribution and its cache behaviors
//	site_lambda.go        role, Function URL and access for a site Lambda
//	origin_webfunction.go the server as a Lambda Web Function
//	site_assets.go        static files uploaded to S3
//	util.go               small helpers
package awssite
