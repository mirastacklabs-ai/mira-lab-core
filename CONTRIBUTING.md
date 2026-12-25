# Contributing

Thanks for helping. Read [concept.md](concept.md) before design work, and open an issue before large changes.

## Containers only

Install nothing on your host except Docker. Builds, tests and linters all run in pinned containers through
`make`:

| Target | What it does |
|---|---|
| `make help` | list all targets |
| `make lint` | markdown, shell and workflow linters |
| `make go-test` / `make go-lint` / `make go-build` | Go code |
| `make go-vet-darwin` | compile the non-Linux stubs |
| `make spdx-check` | every source file has a license header |

Override the Docker command with `make DOCKER="docker --context <name>" <target>`.

## Sign-off (DCO)

Contributions are made under the [Developer Certificate of Origin](https://developercertificate.org/).
Sign every commit to certify you have the right to submit it:

```sh
git commit -s -m "your message"
```

This adds a `Signed-off-by: Your Name <you@example.com>` trailer using your git identity.

## License headers

Every source file starts with an SPDX identifier, using the comment style of the language, for example
`// SPDX-License-Identifier: Apache-2.0` in Go. Use `#` comments in shell, YAML and the Makefile.

## Conduct and security

Participation is governed by the [Code of Conduct](CODE_OF_CONDUCT.md). Report vulnerabilities as
described in [SECURITY.md](SECURITY.md), not in public issues.
