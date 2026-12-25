# internal/strictyaml

The strict YAML decoder for the files that a person writes.

## Owns

- `internal/strictyaml`: `Decode`, `DecodeFile`, and `Path` for a path that such a file names. It imports
  nothing from Jidoka.

## Invariants

- `Decode` refuses an unknown key and a second document, so a typing error never changes a setting
  without a message.

## Tests

- `go test ./internal/strictyaml` (unit)
