## What this changes

<!-- One or two sentences. Link the issue if there is one. -->

## Design review

<!-- New components and changes to IAM, networking, encryption or anything
account-level need one: see contributing/README.md. Small fixes can say
"not needed". -->

Design doc: `contributing/design/<component>/design.md`

## API

**Minimal example**

```ts

```

**Full example (every option)**

```ts

```

## Testing

Test report: `contributing/design/<component>/testing.md`

<!-- A short summary: what was deployed, how many cases passed, the bugs
found and fixed, and anything not tested. See contributing/testing.md. -->

## Checklist

- [ ] The design doc records every decision, its Why, and AWS sources
- [ ] Follows the component layout: a short main file, one file per feature, a test file per feature
- [ ] Roles start empty; access comes from grants; every `*` is explained in the design doc
- [ ] No account-wide settings are changed (preview warns instead)
- [ ] Anything that adds cost or changes behaviour is opt-in
- [ ] Replacements and data loss fail or warn at preview; never silent
- [ ] Schedules use `{ cron, timezone }`; inputs are plain values and ARNs
- [ ] Descriptions and comments are brief (they feed the docs site)
- [ ] Generated SDK changes are committed; nothing generated was edited by hand
- [ ] `go run ./build build` and `go test ./...` pass
- [ ] Deployed to AWS and tested, with security cases (denied and unreachable), grants and refused changes
- [ ] The test report lists bugs found and fixed, known issues, and what wasn't tested

## Open questions

<!-- Anything you weren't sure about. -->

-
