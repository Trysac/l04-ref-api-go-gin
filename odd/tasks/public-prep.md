# Public preparation

Objective: Leave the repository ready to be made public (portfolio plan 2026-12-01, section B, decision 4), without changing its visibility.
Branch: `chore/public-prep`
Delivery: direct merge to main after local `make ci` and a fresh diff review
Runner: `make ci`

## Specs
- S1 Standard clean-up of the portfolio plan: secrets scan over the whole history, no local paths, e-mails or private repository names in the current tree, licence, README with how to run it, how to test it and a link to the r1 spec.
- S2 History is never rewritten here: findings in history go to Miguel with the two ways out (rewrite and force-push, or publish without history).

## Tasks
| ID | Task | Specs | Route | Status | Commit |
|---|---|---|---|---|---|
| P1 | Secrets scan of the whole history: gitleaks 8.30.1 (official release, SHA-256 of the zip checked against the release checksums), repo config and default rules | S1 | inline | done: 0 findings with the repo config; 2 with default rules only, all synthetic fixtures already allow-listed (demo webhook secrets in the seed, forged JWTs, test idempotency keys) | |
| P2 | Remove local paths, personal e-mail and private repository names from the current tree | S1 | inline | done | |
| P3 | README: run, test, link to r1, cross-repo links marked pending publication | S1 | inline | done | |
| P4 | Licence: MIT is already in `LICENSE` (Trysac, 2026); keep MIT or switch to Apache-2.0 | S1 | user | needs-miguel (choose the licence) | |
| P5 | History: commit author addresses are GitHub noreply only; 0 commit(s) in history contain absolute paths of the local Windows user. Rewrite (mailmap + replace-text, force-push) or publish without history | S2 | user | needs-miguel (choose rewrite or publish without history) | |
| P6 | Change visibility to public | S1 | user | needs-miguel (decision 4 of the portfolio plan) | |

## Lessons
- A repository's own `.gitleaks.toml` allow-lists fixtures, so a scan with it alone reports 0; scan again with the default rules (`[extend] useDefault = true`, no allow-list) to see what the allow-list hides, then judge each hit.
- The current tree can be clean while history is not: author addresses and local paths live in old commits; scan `git log --all` too.
