# Security policy

## Supported versions

Only the latest release receives security fixes.

## Reporting a vulnerability

Do not open a public issue. Use
[GitHub private vulnerability reporting](https://github.com/captainyugi00/wandersim-cli/security/advisories/new)
with:

- affected version (`wandersim --version`)
- impact and a minimal reproduction
- any suggested fix

You will get an acknowledgement within 72 hours.

## Scope notes

- The CLI executes tools and writes files on your machine. The file
  broker confines writes to the workspace, and the permission system
  gates tools. A bypass of either is in scope.
- API keys are read from the environment or the OS keychain, never
  written to session transcripts. Any leak of a key to disk or logs is in
  scope.
