# Architecture

The Go host CLI controls Docker Compose and owns local artifacts. The HTTP runner executes inside the lane network and exchanges a bounded JSON job and result over standard streams. The Spring Boot application and runner use no Docker socket or host volumes. PostgreSQL starts with disposable storage.

```mermaid
flowchart LR
    S["Synthetic SQL seed"] --> D["PostgreSQL archive"]
    Q["Ordered HTTP script"] --> R["Recording proxy"]
    D --> R
    R --> W["Versioned workflow"]
    D --> B["Baseline lane"]
    D --> C["Candidate lane"]
    W --> B
    W --> C
    B --> E["HTTP and row comparison"]
    C --> E
    E --> O["JSON report and CLI exit"]
```

## Data flow

- Snapshot creation loads synthetic SQL into PostgreSQL as the application role and exports a custom-format logical archive. The CLI uses the same archived bytes for both restores and ties the recording to their SHA-256 digest and the resolved baseline image ID.
- Recording sends the script through a loopback reverse proxy inside the lane. Replay sends each request directly to the app in the active lane. The transport uses fixed app addressing, preserves query encoding, and keeps step order. It disables redirects and connection reuse so redirects and transport retries cannot change the destination or repeat a request. For version 2, the runner evaluates declared outputs from sanitized responses in its own lane and validates the rendered request before sending it. Recordings retain request templates. See the [workflow format](docs/workflows.md).
- Verification reads initial projections after restore and before app startup. It checks each baseline response against the recording and confirms that the candidate projection starts in the same state before replay. Final PostgreSQL projection reads use a single read-only repeatable-read transaction per lane.
- The comparison ignores object key order and whitespace. Arrays and JSON number representations retain their order or spelling. Database rows use primary-key tuples in PostgreSQL key order. Operations are derived from before and after images. The report orders database findings by table and comparison key and carries row evidence and HTTP findings separately. An optional policy uses version 2 response outputs to establish one-to-one ID mappings for selected HTTP fields and projected PostgreSQL columns. It compares selected references against each lane's own IDs and preserves raw evidence. [Generated ID comparison guide](docs/http-comparison.md) · [ADR 0003](docs/adr/0003-postgres-id-correspondence.md)

## Execution boundaries

Each lane gets a unique internal IPv4 bridge in isolated gateway mode. An ephemeral database administrator secret and a separate non-superuser application secret are scoped to their respective services. Local Compose injects these secrets into the disposable containers. Treat the local Docker operator and application images as trusted, and supply only synthetic datasets and developer-controlled seeds. File mode `0600` protects artifacts from other local accounts. Names of sensitive fields are screened before capture or database export. Free-form values and archives must come from synthetic inputs.

The runner limits each message to 1 MiB, each request to five seconds, and each ordered workflow to 100 steps. The overall CLI deadline is five minutes. A separate cleanup deadline allows deletion of project containers and networks after cancellation. Each configured database table is limited to 10,000 rows with a combined 16 MiB read limit.

The database comparison observes committed final state for the configured tables and columns.

## Local report viewer

The `view` command serves embedded static assets and a synthetic example on IPv4 loopback. It accepts requests for those assets from the bound local address. Real reports are opened through the browser file picker and parsed in browser memory. The viewer uses text-only DOM insertion for report values and displays the verification outcome, HTTP and PostgreSQL differences, and optional generated-ID evidence. PostgreSQL evidence shows aligned primary keys per lane and names columns with a reference mismatch. [Viewer guide](docs/report-viewer.md)
