# Multi-stage build for the Python AI service.
# Stage 1 installs deps into a virtualenv; stage 2 carries only the runtime.
#
# Dependencies are read from pyproject.toml — single source of truth. Adding
# a runtime dep is a one-line change in pyproject.toml; no Dockerfile edit.
# Layer cache is keyed on pyproject.toml so unchanged deps skip reinstall.

FROM python:3.12-slim AS build
ENV PYTHONDONTWRITEBYTECODE=1 \
    PYTHONUNBUFFERED=1 \
    PIP_NO_CACHE_DIR=1 \
    PIP_DISABLE_PIP_VERSION_CHECK=1
WORKDIR /src
RUN apt-get update && apt-get install -y --no-install-recommends gcc && \
    rm -rf /var/lib/apt/lists/*
RUN python -m venv /opt/venv
ENV PATH="/opt/venv/bin:$PATH"

# Manifest first so the dep-install layer caches when pyproject.toml is
# unchanged. README.md is referenced by `readme = ...` in pyproject; a
# minimal `app/__init__.py` stub lets setuptools discover the package
# without the real source (the runtime stage overlays the real `app/`).
COPY pyproject.toml README.md ./
RUN mkdir -p app && : > app/__init__.py
RUN pip install --upgrade pip setuptools wheel && \
    pip install .

FROM python:3.12-slim
ENV PYTHONDONTWRITEBYTECODE=1 \
    PYTHONUNBUFFERED=1 \
    PATH="/opt/venv/bin:$PATH"
WORKDIR /app
COPY --from=build /opt/venv /opt/venv
COPY app ./app
RUN useradd --create-home --uid 1000 svc && \
    mkdir -p /home/svc/.cache && \
    chown -R svc:svc /app /home/svc/.cache
USER svc
EXPOSE 8000
CMD ["uvicorn", "app.main:app", "--host", "0.0.0.0", "--port", "8000"]
