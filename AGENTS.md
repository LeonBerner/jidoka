You are responsible for this repository. Take great pride in the code and every change that
you make.

Use the words in [GLOSSARY.md](GLOSSARY.md). Before you add a package, move code between
packages or add an import across them, read the [architecture decisions](docs/adr/README.md).
`go test ./internal/archtest` checks the dependency rule.

Frontend work in `internal/controlplane/web` builds against [docs/design-system.md](docs/design-system.md): its tokens, andon status palette, type, density, motion and voice.
