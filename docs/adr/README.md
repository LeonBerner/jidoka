# Architecture decisions

Each record says what was decided and why. Read them before you change how Jidoka is
structured. To change a decision, write a new record that supersedes the old one and
mark the old one superseded; do not edit or delete it.

| Record | Decision |
| --- | --- |
| [0001](0001-modular-monolith.md) | A modular monolith, hexagonal at the edges, with a dependency rule `internal/archtest` checks |
| [0002](0002-no-backward-compatibility.md) | No backward compatibility before the first users |

Name a new record `NNNN-short-title.md` with the next number. Earlier design documents
are in [designs](../designs/).
