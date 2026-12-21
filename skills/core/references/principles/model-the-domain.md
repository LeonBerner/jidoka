# Model the domain

Put the rules of the domain in a data structure, not in conditionals spread across files.

- Use a state machine, not booleans that must agree.
- Use a type that cannot hold an invalid value, not checks at every use.
- Use a table or a registry, not an `if`/`switch` that grows a branch for each case.
- Parse outside input once, at the edge, into these types. Trust them inside.

Do not force it. Plain code is right when the shape is small, local and unlikely to grow. A
structure earns its place only if it removes branches or invalid states.

You skipped this principle if a change adds one more branch to a long chain. Another sign is a
second flag that must stay in sync with the first.
