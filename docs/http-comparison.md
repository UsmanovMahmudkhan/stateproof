# Compare generated IDs across HTTP and PostgreSQL

StateProof compares response statuses and JSON bodies exactly by default. Version 2 recordings can opt into generated-ID comparison for declared output fields and selected references to those outputs. Both application versions can create their own order ID while StateProof verifies the later response refers to the order created in that lane.

Add a `comparison` policy to the application config and run `stateproof verify` as usual.

~~~json
{
  "comparison": {
    "version": 1,
    "generatedIDs": [
      {
        "output": "orderId",
        "httpReferences": [
          {"stepId": "find-order", "pointer": "/id"}
        ]
      }
    ]
  }
}
~~~

The `output` names an output declared in the recording. Its producer JSON Pointer is selected automatically. Each reference names a later step and a JSON Pointer into its response. An output can be a nonempty string or a JSON integer written without a decimal, exponent, or negative zero. The comparison requires one-to-one typed mappings. A reference must equal its lane's producer value.

The policy applies when checking that the baseline reproduces the recording and when comparing baseline and candidate responses. A candidate reference to the wrong ID is a regression, even if the raw response matches the baseline. Invalid policies, ambiguous mappings, and invalid baseline references produce incomplete reports. Other HTTP fields and statuses are compared exactly.

The report's optional `comparison` object records a SHA-256 digest of the policy and its resolved producer selectors. `generatedIDMatches` lists differing ID values accepted by the policy. `referenceMismatches` lists references that should have pointed to a different ID, with the expected candidate value and the observed value when present. HTTP differences preserve the original redacted bodies.

Run `bash tests/dependent-replay.sh`, then `bash tests/http-id-comparison.sh` with the CLI and the commerce images built. The [sample config](../examples/commerce/order-http-comparison.json) resolves both HTTP ID differences while preserving both PostgreSQL row differences.

## PostgreSQL columns

Row comparison uses exact primary keys and values by default. To reuse an HTTP output pair during row comparison, add `postgresColumns` to that output's rule. Each entry must name a unique, non-sensitive column already present in the configured table projections.

~~~json
{
  "output": "orderId",
  "httpReferences": [{"stepId": "find-order", "pointer": "/id"}],
  "postgresColumns": [
    {"schema": "public", "table": "orders", "column": "id"},
    {"schema": "public", "table": "order_links", "column": "order_id"}
  ]
}
~~~

StateProof aligns rows when their primary-key tuples differ only by corresponding IDs. A selected value participates in correspondence when it equals its lane's generated ID in the same JSON string or integer representation. Two references to the same unrelated value compare exactly. Equal output IDs also use exact comparison. The restored initial state is always checked exactly. A differing generated ID already present in a selected initial column makes the verification incomplete.

Database differences keep redacted raw rows and their operation labels. When aligned rows have different keys, `key` holds the baseline key and `candidateKey` holds the candidate key. For paired rows with a reference that matches one lane's generated ID only, `idCorrespondenceColumns` names the affected columns. This can flag a wrong reference even when both raw rows have the same text. The policy digest includes the PostgreSQL selectors.

Run `bash tests/postgres-id-comparison.sh` after building the CLI and commerce images. The [PostgreSQL sample config](../examples/commerce/order-postgres-comparison.json) has one scenario where corresponding rows are equivalent and one where a wrong database reference produces a regression with unchanged HTTP results.
