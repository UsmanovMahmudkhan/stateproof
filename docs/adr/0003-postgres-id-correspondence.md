# ADR 0003 — Map projected PostgreSQL IDs from HTTP outputs

**Status** Accepted

Reuse the typed, one-to-one HTTP output pair for each explicitly selected PostgreSQL column. A row comparison key preserves PostgreSQL primary-key order and replaces matching column values with a tagged token. Literal values in selected columns receive a separate tag. This keeps ordinary values distinct from generated IDs and detects a reference to the other lane's ID even when the two raw field values are equal.

Match the restored initial projections exactly. A differing generated ID already present in either lane's shared initial projection makes the run incomplete because an old row or reference could be mistaken for a new ID. Match final primary-key tuples before comparing row fields. Keep raw values and keys in reported evidence and include both keys for aligned rows whose keys differ.

The policy uses the existing read-only projections. Each selector applies to one explicitly projected column and one declared output. [PostgreSQL JSON conversion](https://www.postgresql.org/docs/17/functions-json.html) · [Generated ID comparison guide](../http-comparison.md)
