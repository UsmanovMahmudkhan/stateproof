# HTTP workflow format

A script contains a `version` and an ordered `requests` array. Each request declares an `id`, `method`, and origin-relative `path`, with optional `headers` and JSON `body`. Recording saves those requests alongside sanitized response observations. Verification compares the baseline to the recording before comparing the candidate.

## Version 2 bindings

Declare `outputs` on a request to select values from its response. Each name must be unique across the workflow. Select an output using a JSON Pointer and declare its type as `string`, `number`, or `boolean`. An empty pointer selects the root value. [JSON Pointer specification](https://www.rfc-editor.org/rfc/rfc6901)

~~~json
{
  "version": 2,
  "requests": [
    {
      "id": "create-order",
      "method": "POST",
      "path": "/orders",
      "body": {"totalCents": 1250},
      "outputs": {"orderId": {"pointer": "/id", "type": "string"}}
    },
    {
      "id": "find-order",
      "method": "GET",
      "path": "/orders/{{orderId}}"
    }
  ]
}
~~~

A later request can use an earlier output in either location.

- **Path segment.** Write `{{orderId}}` as the entire segment. StateProof URL-escapes the string value. Empty values, path separators, percent signs, control characters, and dot segments are rejected. Query strings and headers are static.
- **JSON body.** Start with a JSON body such as `{"id":null}` and add `"bodyBindings": {"/id": "orderId"}` to the request. The destination must exist. A bound value keeps its declared JSON type. Destinations cannot overlap.

The recorder and the two replay environments each use values from their own responses. Stored requests retain templates. StateProof validates binding dependencies before replay and stops with an incomplete outcome when a runtime output is missing, redacted, larger than 1 KiB when encoded as JSON, or of the wrong type. Selectors cannot target sensitive fields. Every rendered request passes the standard target and data validation.

Comparison uses the actual status, JSON response, and observed database rows, including generated values. Baseline responses must reproduce the recording. In the [synthetic order example](../examples/commerce/order-workflow.json), both lookups succeed with distinct IDs. Exact comparison reports those differences with exit code `1`.

Version 1 scripts and recordings continue to use literal paths and bodies.

## Run the order example

With the CLI and commerce images built, run `bash tests/dependent-replay.sh`. It saves the recording and verification report under `out/dependent-replay/`.
