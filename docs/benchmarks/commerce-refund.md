# Commerce refund acceptance result

On 2026-12-10, StateProof ran an ordered synthetic refund workflow against Spring Boot 4.2.0 and PostgreSQL 17.10 in independent Docker Compose lanes. Each verification restored a common logical archive before the application started. The recording captured HTTP 201 for refund submission and HTTP 200 for refund lookup.

| Verification | Exit code | HTTP differences | Database differences |
| --- | --- | --- | --- |
| Baseline against itself | 0 | 0 | 0 |
| Baseline against faulty candidate | 1 | 0 | 1 |
| Repeat from fresh restores | 1 | 0 | 1 |

Both faulty runs reported the same change to `public.payments`, primary key `payment-1`. The starting `refunded_cents` was 0. The baseline committed 300 and the candidate committed 600. Both applications reported a refund of 300 cents through HTTP.

Run `make demo` to regenerate the three reports, or `make acceptance` when the CLI and images are already available. The acceptance script checks the exit codes, compares the complete repeated report, and verifies each amount. These observations cover one seeded regression and its control. [Fixture configuration](../../examples/commerce/config.json) · [Acceptance script](../../tests/demo.sh)
