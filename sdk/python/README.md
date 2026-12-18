# Anvil — Python SDK

Secure-by-default cloud infrastructure components for [Pulumi](https://www.pulumi.com/).

## Install

```bash
pip install anvil-cloud
```

## Quick start

```python
import anvil_cloud as anvil

def main(ctx):
    bucket = anvil.aws.Bucket("my-data", data_classification="sensitive")
    ctx.export("bucket_name", bucket.bucket_name)

anvil.run(anvil.AppConfig(run=main))
```

## Links

- [GitHub](https://github.com/anvil-cloud/anvil)
- [npm (Node SDK)](https://www.npmjs.com/package/@anvil-cloud/sdk)
- [Go SDK](https://pkg.go.dev/github.com/anvil-cloud/anvil/sdk/go/anvil)

## License

Apache-2.0
