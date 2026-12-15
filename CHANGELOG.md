# Changelog

## 2026-12-16

- The report viewer shows aligned PostgreSQL keys per lane and names the columns responsible for generated ID reference mismatches.

## 2026-12-15

- Added opt-in generated ID matching for projected PostgreSQL keys and references, including regressions with identical raw row values.

## 2026-12-14

- The local report viewer shows generated-ID matches, wrong references, and the HTTP comparison policy digest.

## 2026-12-13

- Added opt-in HTTP comparison for generated IDs. Reports record matched IDs, incorrect references, and the applied policy digest.

## 2026-12-12

- Added a local report viewer for verification outcomes and side-by-side HTTP and PostgreSQL evidence.

## 2026-12-11

- Version 2 workflow recordings support typed outputs from earlier responses and lane-local bindings in request paths and JSON bodies.

## 2026-12-10

- GitHub Actions builds one commerce JAR, scans its dependencies, and uses the same artifact to build both Docker images for acceptance testing. Commits on development branches run verification through their pull requests.
