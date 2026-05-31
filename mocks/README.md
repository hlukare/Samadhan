# Mocks

Stubbed UBI internal systems. Real UBI access only arrives after the prototype is approved — until then every "internal" dependency in `docs/SAMADHAN-Master-Plan.md` §11.2 is mocked here, exposing the same shape we expect from the real systems so production code paths stay unchanged.

| Mock | Planned endpoints | Consumed by |
|---|---|---|
| `finacle/` | `GET /customer/{cif}` · `GET /account/{accno}` | identity-svc, ticket-svc, agent dashboard |
| `npci/` | `GET /txn/{rrn}` · `GET /upi/status/{rrn}` | LangGraph agent tool `check_transaction` |
| `crm/` | `GET /customer-by-phone/{phone}` · `GET /customer-by-email/{email}` · `GET /customer-by-vpa/{vpa}` | identity-svc lookup |
| `rbi-cms/` | Next.js form mocking the RBI CMS portal UI. POSTs to the Go gateway, which publishes `complaints.raw` with `channel=rbi_cms`. | gateway / ingestion path |

## Discipline

- Each mock service ships as its own folder with a `main.go` (or `app.py`), a `Dockerfile`, and seed data the smoke tests can rely on.
- Mocks live behind their service name in the Docker network (`finacle:8090`, `npci:8091`, `crm:8092`, `rbi-cms:8093`) — production swaps in real DNS without touching consumer code.
- Each mock is added to `docker-compose.yml` only when its consumer is ready to use it — no dead services.
- Seed data is deterministic and committed; smoke tests assert against specific known IDs.

## Status

Walking-skeleton scope: placeholders only. Real mock implementations land alongside the consumers that need them (identity-svc, ticket-svc, the agent loop).
