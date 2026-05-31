# Postgres Migrations

Applied via `golang-migrate`. Naming: `NNN_descriptive_name.{up,down}.sql`.

## Rules

1. **Never edit a shipped migration.** Write a new one to undo or alter.
2. **`up` and `down` are both required.** Down must reverse exactly what up does.
3. **`001_initial.up.sql` is a copy of `contracts/schema.sql`.** If the canonical schema changes:
   - Update `contracts/schema.sql` first
   - Write a NEW migration (`002_*`, `003_*`) with the delta
   - Do **not** edit `001_initial.up.sql`
4. **Verify in CI.** `make validate` re-applies the full migration sequence to an ephemeral Postgres.

## Applying

Done by `seed/run.sh` and `make seed`. Direct:

```bash
migrate -path backend/migrations -database "$POSTGRES_DSN" up
```
