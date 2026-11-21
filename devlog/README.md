# devlog — how this repository was built (schema `devlog.v1`)

The development log is part of the product: it lets the R1 family compare the cost of
building each stack. All numbers are measured; estimates carry `"estimated": true` and the
method.

| File | One line per |
|---|---|
| `sessions.jsonl` | work session (tokens from `npx ccusage@latest session --json`, `token_source`) |
| `errors.jsonl` | error, failure or rework that cost time |
| `phases.jsonl` | phase closed (F0–F6) |
| `ci.jsonl` | local validation run, appended automatically by `scripts/run_ci.py` |
| `journal.md` | day: what was done, what failed, what was learned, decisions (links ADRs) |

Regenerate the report (`docs/development-report.md` + SVG charts in `docs/img/`):

```bash
python scripts/devlog_report.py   # or: make report
```

The pre-push hook (`scripts/prepush.py`) skips the rerun only when the last `ci` line
is green for an ancestor commit and every change since then is under `devlog/` (committing
the ci line would otherwise loop forever).
