# ADR 0001 — Logical snapshots and committed state

**Status** Accepted

Use stock PostgreSQL logical archives and Docker Compose. Restore the same archive into each disposable database before any application starts. Capture configured table projections in read-only transactions and compare by primary key. Pin the archive to the recording by its digest.

Logical restores support a reusable local developer workflow with stock PostgreSQL and make the isolation boundary explicit. Each run incurs a full restore and a bounded read of configured tables. [PostgreSQL pg_restore reference](https://www.postgresql.org/docs/17/app-pgrestore.html) · [Vive la Différence](https://www.vldb.org/pvldb/vol18/p2018-zhu.pdf) · [Service Weaver evaluation driver](https://github.com/ServiceWeaver/database/tree/main/bankofanthos_prototype)
