# StateProof engineering guide

Read [ARCHITECTURE.md](ARCHITECTURE.md) before changing an engine component. Keep changes small and testable. Document consequential decisions under [docs/adr](docs/adr/).

- Keep the host CLI, Docker orchestration, isolated HTTP runner, PostgreSQL observation, and comparison logic independent.
- Exercise changes through the CLI and add targeted coverage for new replay, isolation, or differential behavior. Run `make test`, `make demo`, and any affected integration checks. Use the native targets when Docker build storage is constrained.
- Keep sample data synthetic. Use approved network boundaries for application execution, generated sandbox credentials, and sensitive-data redaction before persisting evidence.
- Pin infrastructure dependencies and review upstream licenses. Record measured benchmark results.
- Treat scripts, recordings, and responses as untrusted input. Report incomplete verification explicitly.
