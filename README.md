```
> wandersimâ–®
```

# wandersim-cli

`// agentic coding, in your terminal`

The command-line agent for [wandersim](https://wandersim.lol): one binary, a
resource-bounded Go middleware under every agent, and layered agent swarms that
slice a task into small, self-verified steps.

> Status: skeleton. The terminal UI and middleware come first; the wandersim
> API is wired in later.

## Build

```sh
make build      # ./bin/wandersim
make run        # build and start
make check      # lint + race tests (what CI runs)
```

Requires Go (see `go.mod`) and, for networking, Python 3.12+ with `wreq`.

## Layout

```
cmd/wandersim/        entry point; calls the composition root
internal/app/         composition root: the only place concrete types are wired
internal/buildinfo/   version metadata stamped at link time
```

More packages land with their issues; see the epics on the
[issue tracker](https://github.com/captainyugi00/wandersim-cli/issues?q=label%3Aepic).

## Docs

- [AGENTS.md](AGENTS.md): working rules for agents and humans
- [CONTRIBUTING.md](CONTRIBUTING.md): GitHub flow and coding standards
- [docs/](docs/README.md): architecture, brand, performance, commands, ADRs
- [CHANGELOG.md](CHANGELOG.md) · [SECURITY.md](SECURITY.md) · [CODE_OF_CONDUCT.md](CODE_OF_CONDUCT.md)

## License

See [LICENSE](LICENSE).
