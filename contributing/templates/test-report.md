# <Component> — test report

Copy this file to `contributing/design/<component>/testing.md`. How to test:
`contributing/testing.md`.

**Date:** <date>
**Branch / commit:** <branch> @ <commit>
**Region:** <region>
**Test app:** <path>, phases <list>

Everything below was run against real AWS unless marked otherwise.

Legend: ✅ pass · ❌ failed (bug) · 🔧 failed, fixed, re-verified on AWS ·
⚠️ fixed, unit tests only · ⏭ not run

---

## 1. Scope

What was tested, and which design decisions each part covers.

## 2. How it was run

| Round | What | Code |
|---|---|---|
| 1 | Full plan | <commit> |
| 2 | Failed cases re-run after fixes | <commit> |

## 3. Results

### Phase 1 — Baseline

| Case | Expected | Result | Evidence |
|---|---|---|---|
| Fresh deploy with the minimal example | Deploys, works | | |
| Redeploy, no changes | No diff | | |

### Phase 2 — Security

| Case | Expected | Result | Evidence |
|---|---|---|---|
| Role calls an action it wasn't granted | `AccessDenied` | | |
| Something without a grant tries to connect | Unreachable | | |

### Phase 3 — Grants

| Case | Expected | Result | Evidence |
|---|---|---|---|
| | | | |

### Phase 4 — Refused changes and warnings (preview)

| Change | Expected | Result | Message shown |
|---|---|---|---|
| | Fails at preview | | |

### Phase 5 — Changes and destroy

| Case | Expected | Result | Evidence |
|---|---|---|---|
| | | | |

## 4. Bugs found and fixed

| # | Bug | Fix | Re-verified on AWS |
|---|---|---|---|
| 1 | | | ✅ / ⚠️ unit tests only |

## 5. Known issues and gaps

What's still wrong, or is a known limitation (with why).

## 6. Not tested

What wasn't tested, and why.

## 7. Unit tests

| File | Covers |
|---|---|
| | |

## 8. Cleanup

Everything destroyed: yes / no (what's left, and why).
