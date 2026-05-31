# SAMADHAN AI Service

Python FastAPI service: triage, embedding, RAG, drafting, agent loop.

See [`../docs/SAMADHAN-Master-Plan.md`](../docs/SAMADHAN-Master-Plan.md) and
[`../docs/SAMADHAN-Operations-Spec.md`](../docs/SAMADHAN-Operations-Spec.md)
for the architecture and runtime rules; this folder owns the implementation.

Conventions: [`../docs/conventions/python.md`](../docs/conventions/python.md).

Build / run via root [`Makefile`](../Makefile) and
[`../docker-compose.yml`](../docker-compose.yml) — no ad-hoc `pip install`
or `uvicorn` invocations in this directory.
