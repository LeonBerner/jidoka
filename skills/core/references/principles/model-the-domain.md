# Model the domain

Put the rules of the domain in a data structure, not in conditionals spread across files.

- A state machine instead of booleans that must agree.
- A type that cannot hold an invalid value instead of checks at every use.
- A table or registry instead of an `if`/`switch` that grows a branch per case.
- Parse outside input once, at the edge, into these types. Trust them inside.

Do not force it. Plain code is right when the shape is small, local and unlikely to grow. A
structure earns its place only if it removes branches or invalid states.

The sign that you skipped this: a change adds one more branch to a long chain, or a second flag
that must stay in sync with the first.
