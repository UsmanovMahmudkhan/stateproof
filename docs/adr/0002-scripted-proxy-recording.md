# ADR 0002 — Scripted reverse-proxy recording

**Status** Accepted

Use a versioned JSON request script and a loopback reverse proxy inside the recording lane. Export approved HTTP fields, redacted response JSON, and ordered observations. Use fixed local origins for replay and bind each recording to the snapshot and baseline image that produced it.

This contract makes the recorder reusable across compatible Spring Boot applications and keeps application ports off the host. It works with synthetic scripts whose request identifiers are already known. [Keploy capture approach](https://github.com/keploy/keploy)
