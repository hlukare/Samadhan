#!/usr/bin/env bash
# ngrok-tunnel.sh — expose the WhatsApp ingestion adapter to the public
# internet so Meta's WhatsApp Cloud API can reach the webhook.
#
# Meta requires an HTTPS callback URL. In local dev the adapter listens on
# http://localhost:${WHATSAPP_HOST_PORT:-8081}; ngrok gives it a public
# https URL. Register that URL (+ /webhook/whatsapp) in the Meta app's
# WhatsApp > Configuration > Webhook, with the verify token you set in
# WHATSAPP_VERIFY_TOKEN.
#
# Prerequisites:
#   - ngrok installed + authed (https://ngrok.com, `ngrok config add-authtoken <t>`)
#   - the stack is up (`make up`) so the adapter answers on the host port
#
# Usage:
#   ./ops/ngrok-tunnel.sh
#
# Then watch the ngrok UI (printed below) for the https forwarding URL.

set -euo pipefail

PORT="${WHATSAPP_HOST_PORT:-8081}"

if ! command -v ngrok >/dev/null 2>&1; then
    echo "ngrok not found. Install from https://ngrok.com/download and run:" >&2
    echo "  ngrok config add-authtoken <your-token>" >&2
    exit 1
fi

# Sanity-check the adapter is actually answering before we tunnel to it.
if ! curl -fsS "http://localhost:${PORT}/health" >/dev/null 2>&1; then
    echo "WhatsApp adapter not responding on http://localhost:${PORT}/health" >&2
    echo "Bring the stack up first:  make up" >&2
    exit 1
fi

cat <<INFO
==> Tunnelling http://localhost:${PORT} (ingestion-whatsapp)

   Once ngrok is up, copy the https forwarding URL and register in Meta:

     Callback URL : https://<ngrok-subdomain>.ngrok-free.app/webhook/whatsapp
     Verify token : \$WHATSAPP_VERIFY_TOKEN   (must match your .env)

   Then subscribe the app to the "messages" webhook field.
   ngrok inspector (replayed requests): http://localhost:4040
INFO

exec ngrok http "${PORT}"
