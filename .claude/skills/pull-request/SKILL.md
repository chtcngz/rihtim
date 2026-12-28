---
name: pull-request
description: Check, open, follow and merge a pull request of rihtim or datacc with one short command per step. Use whenever finished work is to be committed, sent as a pull request or merged into main ("PR aç", "main'e al", "birleştir"), before running the whole test suite by hand, and when a check of a pull request failed on GitHub. Not for publishing a version (skill release, in rihtim).
---

# From finished work to main

`scripts/pr.mjs` does the steps and prints only what matters. Do not call `gh api` for these one by one, and do not read whole logs.

```bash
node scripts/pr.mjs check                                  # local checks of what changed; prints only failures (--all: every one)
node scripts/pr.mjs open --title "fix(web): …" --body /tmp/body.md   # pushes, opens it, prints the link
node scripts/pr.mjs state 123                              # one line: green, waiting for which, failed which, conflict, open reviews
node scripts/pr.mjs log 123                                # only the failing lines of the failed checks
node scripts/pr.mjs merge 123                              # squash; refuses unless green; publishes nothing
```

1. **Commit, then `check`.** While you work, run only the tests of what you changed; `check` once at the end. After a failure run that
   test alone, not `check` again. A changed screen also needs the skill `screenshots`, and in rihtim `ui-test`.
2. **`open`.** Title as a Conventional Commit. The body follows `.github/PULL_REQUEST_TEMPLATE.md` where there is one: what and why in
   a few lines, which tests were added, what was not tried. In rihtim code without a test fails, unless the label `no-tests-needed`
   is on it and the body says why.
3. **Wait without looking.** Checks take 5 to 15 minutes. Subscribe to the pull request or set one timed check, and end the turn; every
   look in a long conversation costs the whole conversation again.
4. **`merge`** when the owner's rules allow it. Do in the same step what closes the work: notes, checklist, message.

Traps:
- A cancelled macOS build is not required and gives no notice; the script does not wait for it.
- rihtim publishes on each push to main, unless the title ends with `[skip release]`: `merge` adds it. `--release` leaves it out, only
  with the owner's OK for that release.
- datacc publishes when `chore(main): release X.Y.Z` is merged: the script refuses that one without `--release`.
- CONFLICT: `git fetch origin main && git merge origin/main`, `check`, push. Never force-push a branch others may have.
- `main` is formatted with the Go of go.mod; a newer gofmt differs. `check` uses the right one.

The skill and the script are the same in rihtim and datacc: change both.
