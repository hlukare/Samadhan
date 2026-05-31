# Real WhatsApp setup (Meta Cloud API)

How to switch SAMADHAN's WhatsApp channel from the mock UI to a real
WhatsApp number, so a complaint typed on an actual phone lands as a ticket
and the reply is delivered back to that phone.

> The code is already wired on both sides. Inbound verification +
> `X-Hub-Signature-256` checking live in `ingestion-whatsapp`; outbound
> Graph API sending lives in the `notification-dispatcher`
> (`backend/internal/dispatch/channels/whatsapp_cloud.go`). This doc is the
> account + tunnel config, which only you can do — it needs a Meta login.

## What you do vs. what's already done

| Step | Who | Status |
|---|---|---|
| Inbound webhook verify handshake | code | done |
| Inbound HMAC signature check | code | done |
| Outbound Graph API send (real wamid) | code | done (env-gated) |
| Create Meta app + WhatsApp product | you | manual |
| Get phone-number-id, token, app secret | you | manual |
| ngrok tunnel + webhook registration | you | helper provided |

## 1. Create the Meta app

1. Go to <https://developers.facebook.com> → My Apps → Create App → type
   **Business**.
2. Add the **WhatsApp** product. Meta provisions a free test phone number
   and a temporary 24-hour access token.
3. Under **WhatsApp → API Setup** note:
   - **Phone number ID** (the sending number's id, not the number itself)
   - **Temporary access token** (24 h; generate a permanent System User
     token later for a stable demo)
4. Add up to 5 **recipient test numbers** (the phones you'll demo from).
   Each must reply to Meta's opt-in confirmation once.
5. Under **App Settings → Basic** copy the **App Secret**.

## 2. Fill in `.env`

```dotenv
# Inbound (ingestion-whatsapp)
WHATSAPP_VERIFY_TOKEN=pick-any-random-string   # you type this in Meta too
WHATSAPP_APP_SECRET=<App Secret from step 1.5>

# Outbound (notification-dispatcher)
WHATSAPP_PHONE_NUMBER_ID=<Phone number ID from step 1.3>
WHATSAPP_ACCESS_TOKEN=<access token from step 1.3>
WHATSAPP_GRAPH_VERSION=v21.0
```

Restart the two services so they pick up the env:

```bash
docker compose up -d --force-recreate ingestion-whatsapp notification-dispatcher
```

The dispatcher logs `whatsapp adapter: real Cloud API` at startup when the
token + phone-number-id are present (otherwise `whatsapp adapter: stub`).

## 3. Expose the inbound webhook with ngrok

Meta needs a public HTTPS callback. The stack must be up first.

```bash
make up
./ops/ngrok-tunnel.sh        # tunnels localhost:8081, prints the https URL
```

## 4. Register the webhook in Meta

In **WhatsApp → Configuration → Webhook → Edit**:

- **Callback URL**: `https://<ngrok-subdomain>.ngrok-free.app/webhook/whatsapp`
- **Verify token**: the exact `WHATSAPP_VERIFY_TOKEN` from your `.env`

Click **Verify and save** — Meta fires a GET handshake; the adapter echoes
the challenge and the webhook turns green. Then **subscribe** the app to the
**messages** field.

## 5. Test the round trip

1. From a registered test phone, WhatsApp the test number:
   *"My UPI payment UPI-2026-100005 failed but money was debited, please
   refund."*
2. Watch it land: `/tickets` in the dashboard, or
   `docker compose logs -f ingestion-whatsapp`.
3. The pipeline triages → agent loop → drafts a reply. For an auto-send
   (Class A/B, confidence ≥ 0.85) the dispatcher sends it back to the phone;
   for HITL, open the ticket and click **Send draft**.
4. Confirm the outbound: `make m18-outbox` shows the row with the real
   `wamid....` external id, and the reply arrives on the phone.

## Notes / gotchas

- **24-hour window**: free-text replies only deliver if the customer
  messaged within the last 24 h. The demo always replies inside that window.
  Outside it Meta requires a pre-approved message template — out of scope
  here; the adapter surfaces Meta's error so the outbound is recorded as
  failed rather than silently dropped.
- **Token expiry**: the API-Setup token lasts 24 h. For a stable recorded
  demo, create a permanent token via Business Settings → System Users.
- **Falling back to mock**: leave `WHATSAPP_ACCESS_TOKEN` /
  `WHATSAPP_PHONE_NUMBER_ID` blank and the outbound returns to the stub;
  the `/mock` page still drives inbound. Nothing breaks offline.
- **ngrok URL changes** on each restart (free tier). Re-register the webhook
  callback URL whenever you restart the tunnel, or use a reserved domain.
