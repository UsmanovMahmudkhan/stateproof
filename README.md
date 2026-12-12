# StateProof

Stateful regression testing for backend services.

## About

StateProof is a Go CLI that records HTTP workflows and replays them against two versions of a Spring Boot application. Each version starts from the same PostgreSQL snapshot in an isolated Docker environment. StateProof compares API responses and committed database rows, so engineers can catch unintended writes even when the API responses match.

## Quick start

On Linux, install Docker Engine 28 or newer with Docker Compose v2 and Buildx, GNU Make, Bash, and Python 3. Run the demo from the repository root.

```bash
make demo
```

The standard build uses Docker for Go and Java. On hosts with Go 1.26.12, a Java 21 JDK, and Maven installed, use the native build to reduce disk usage.

```bash
make demo BUILD_MODE=native
```

With the CLI and images already built, run the acceptance workflow again with `make acceptance`.

The fixture submits a 300-cent refund, then reads it back. Both versions return HTTP 201 and 200 with identical JSON. StateProof reports that the baseline payment has 300 refunded cents and the faulty candidate has 600. The script checks a baseline-versus-baseline control and reruns the candidate to confirm the same report.

The demo writes verification reports to `out/demo/`. The CLI exits `1` for the expected faulty verification. The acceptance script exits successfully when it confirms that result.

## Verify another Spring Boot application

1. Build both application images locally. Supply a trusted synthetic SQL seed with your PostgreSQL schema and initial data.
2. Copy the [example configuration](examples/commerce/config.json). Set the image references, HTTP port, readiness path, and PostgreSQL table projections. Include every primary-key column for each projected table. The image must support Spring Boot datasource configuration and a port between 1024 and 65535. StateProof supplies the network bind address, datasource URL, user, and password file. Use synchronous, committed HTTP operations against the seeded schema.
3. Copy the [request script](examples/commerce/refund-workflow.json). Use unique step IDs and origin-relative paths. The CLI supports JSON or empty HTTP bodies and the optional `Accept` and `Content-Type` request headers. Use fixed, synthetic identifiers so later steps can reference earlier records.
4. Build StateProof and fetch its pinned PostgreSQL image with `make build postgres`. Create an output directory and run the three commands with your inputs.

       mkdir -p out
       bin/stateproof snapshot --seed seed.sql --out out/app.dump
       bin/stateproof record --config app.json --script requests.json --snapshot out/app.dump --out out/workflow.json
       bin/stateproof verify --config app.json --workflow out/workflow.json --snapshot out/app.dump --out out/report.json

| Verify exit code | Report outcome | Meaning |
| --- | --- | --- |
| 0 | `equivalent` | The baseline reproduced the recording and both versions had equivalent observed behavior. |
| 1 | `regression` | At least one compared HTTP response or database row differed between versions. |
| 2 | `incomplete` | Input validation, environment setup, baseline reproduction, execution, observation, or cleanup failed. |

## Inspect a verification report

With the CLI built, start the local viewer and open the loopback URL it prints.

    bin/stateproof view

The viewer opens a synthetic example. Use **Open report** to inspect a JSON file from `stateproof verify`. Switch between HTTP steps and PostgreSQL rows to compare baseline and candidate evidence. See the [viewer guide](docs/report-viewer.md).

## Replay dependent requests

Version 2 workflows can use a value returned by an earlier response in a later request. For example, an order lookup uses the ID returned when that same environment created the order. See the [workflow format](docs/workflows.md) and [order example](examples/commerce/order-workflow.json).

Opt-in HTTP comparison can treat explicitly mapped generated IDs as equivalent while checking their later references and other response fields. See the [HTTP comparison guide](docs/http-comparison.md).

## Data and isolation

StateProof uses synthetic seed data and synthetic unauthenticated requests. StateProof creates separate internal networks without a host gateway or published ports and applies configured resource limits on cgroup-enabled Docker daemons. The Docker operator controls the host and its daemon.

The recording keeps only approved request headers and JSON content metadata. It rejects recognized credential fields in requests and redacts those fields recursively in response JSON. Use the config's `redactFields` list for additional application field names, and omit sensitive columns from database projections. Seed archives contain the original synthetic rows. StateProof writes artifacts with owner-only file permissions.

## Development

Run `make test` for formatting, vet, race-tested Go tests, and the row-order fuzz test. Use `make test-native` with a local Go installation. After the commerce acceptance run, `make failure-cases` checks incomplete runs and cleanup. With Go installed, `make isolation` probes network isolation between live PostgreSQL instances.

See the [architecture](ARCHITECTURE.md) and the [commerce verification example](docs/benchmarks/commerce-refund.md).
