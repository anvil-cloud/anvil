# Contributing to Anvil

Thanks for wanting to help. Bug reports, docs fixes, new components and ideas
are all welcome.

**The full guide is [`contributing/README.md`](contributing/README.md).** If
you use an AI agent, point it at [`AGENTS.md`](AGENTS.md).

## The short version

- **Small fixes** (typos, docs, obvious bugs): open a PR directly.
- **New components, or changes to IAM, networking, encryption or anything
  account-level:** design first, then code. Work through
  [`contributing/design-review.md`](contributing/design-review.md), record
  your decisions in `contributing/design/<component>/design.md`, then build
  it. Both go in one PR. PRs that need a design review and arrive without one
  aren't accepted.
- **Deploy it for real and test it,** security included, following
  [`contributing/testing.md`](contributing/testing.md). The test report says
  what passed, what broke and what you fixed.
- **AI is welcome, slop is not.** Messy code, no design decisions, or not
  following the folder structure gets the PR closed.

Not sure where to start? Open a
[Discussion](https://github.com/anvil-cloud/anvil/discussions) or try a
[good first issue](https://github.com/anvil-cloud/anvil/labels/good%20first%20issue).

## Quick setup

```sh
git clone https://github.com/anvil-cloud/anvil.git
cd anvil
go run ./build build
go test ./...
```

Prerequisites and build commands: [`contributing/README.md`](contributing/README.md#setup).

## Security issues

Report vulnerabilities privately through
[GitHub security advisories](https://github.com/anvil-cloud/anvil/security/advisories/new).

## License

By contributing, you agree that your contributions are licensed under the
[Apache-2.0 License](LICENSE).
