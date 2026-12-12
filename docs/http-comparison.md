# Compare generated IDs in HTTP responses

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

The policy applies when checking that the baseline reproduces the recording and when comparing baseline and candidate responses. A candidate reference to the wrong ID is a regression, even if the raw response matches the baseline. Invalid policies, ambiguous mappings, and invalid baseline references produce incomplete reports. Other HTTP fields and statuses are compared exactly. PostgreSQL state and row keys use exact comparison.

The report's optional `comparison` object records a SHA-256 digest of the policy and its resolved producer selectors. `generatedIDMatches` lists differing ID values accepted by the policy. `referenceMismatches` lists references that should have pointed to a different ID, with the expected candidate value and the observed value when present. HTTP differences preserve the original redacted bodies.

Run `bash tests/dependent-replay.sh`, then `bash tests/http-id-comparison.sh` with the CLI and the commerce images built. The [sample config](../examples/commerce/order-http-comparison.json) resolves both HTTP ID differences while preserving both PostgreSQL row differences.
