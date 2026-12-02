# CLAUDE.md

@AGENTS.md

## Claude Code notes

- The rules above are canonical; this file only adds Claude-specific notes.
  Put shared guidance in AGENTS.md, not here.
- Run `make check` before proposing a commit. Run `go test ./... -update`
  only when a UI change is intended, and review the golden diff.
- When work spans several issues, finish and merge one PR before
  branching the next from `main`.
