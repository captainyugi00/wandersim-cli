# Architecture decision records

`// why the code is shaped the way it is`

Each record states one decision, its context and its consequences. Records
are immutable once accepted; a later record supersedes an earlier one.

| # | decision | status |
|---|---|---|
| [0001](0001-layering.md) | Inward layering with ports and a composition root | accepted |
| [0002](0002-wreq-sidecar-transport.md) | All HTTP through one shared wreq-python sidecar | accepted |
| [0003](0003-typed-config-and-embedded-data.md) | Typed config and embedded data instead of literals | accepted |
| [0004](0004-registries.md) | Registries for every extensible set | accepted |
| [0005](0005-browser-automation-through-obscura.md) | Browser automation through obscura | accepted |
| [0006](0006-per-call-provider-selection.md) | Per-call provider selection and an account-wide request gate | accepted; `auto` superseded by 0008 |
| [0007](0007-sidecar-bootstrap.md) | The CLI provisions the sidecar's Python itself | accepted |
| [0008](0008-no-key-fails-loudly.md) | Without an API key, fail loudly instead of answering with the mock | accepted |
| [0009](0009-scripted-code-only-in-mock-mode.md) | Scripted code runs only in mock mode, chosen at the composition root | accepted; intent lexicon removed by 0010 |
| [0010](0010-the-model-starts-swarms.md) | The model starts swarms with a tool, not a keyword lexicon | accepted |

New record: copy the newest file, take the next number, open a `docs/<issue>-adr-...` PR.
